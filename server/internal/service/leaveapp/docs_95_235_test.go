package leaveapp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"customer-support/internal/service/leavecalc"
)

// 95-235: 승인·취소 시점 HWPX 보관.

func annualIn235(date string) Input {
	return Input{TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: date, EndDate: date, Reason: "연차"}
}

func setup235(t *testing.T) (*Service, string, string) {
	svc, head, staff := testSvc(t)
	setNow234(svc, time.Date(2026, 8, 7, 10, 0, 0, 0, time.Local))
	svc.DocDir = t.TempDir()
	register234(t, svc, staff, 15*480, "2026-12-31")
	return svc, head, staff
}

func TestMigration130LeaveDocuments235(t *testing.T) {
	svc, _, _ := testSvc(t)
	var n int
	if err := svc.DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='leave_documents'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("leave_documents 테이블 %d err=%v", n, err)
	}
	if _, err := svc.DB.Exec(`INSERT INTO leave_documents(doc_id, leave_req_id, kind) VALUES('a','L1','approved')`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DB.Exec(`INSERT INTO leave_documents(doc_id, leave_req_id, kind) VALUES('b','L1','approved')`); err == nil {
		t.Fatal("같은 (문서, 종류) 가 중복 저장됨")
	}
	if _, err := svc.DB.Exec(`INSERT INTO leave_documents(doc_id, leave_req_id, kind) VALUES('c','L1','bogus')`); err == nil {
		t.Fatal("잘못된 kind 가 저장됨")
	}
}

func TestApprovalQueuesAndGeneratesHWPX235(t *testing.T) {
	svc, head, staff := setup235(t)
	id := approvedLeave234(t, svc, head, staff, annualIn235("2026-08-12"))
	d, err := svc.Doc(id, DocApproved)
	if err != nil || d == nil || d.Status != "pending" {
		t.Fatalf("승인 직후 보관 대기 %+v err=%v", d, err)
	}
	if done, failed := svc.RunPendingDocs(10); done != 1 || failed != 0 {
		t.Fatalf("생성 done=%d failed=%d", done, failed)
	}
	d, _ = svc.Doc(id, DocApproved)
	if d.Status != "ok" || d.Size <= 0 || d.SHA256 == "" || d.FilePath == "" {
		t.Fatalf("보관 결과 %+v", d)
	}
	if filepath.IsAbs(d.FilePath) || strings.Contains(d.FilePath, "..") {
		t.Fatalf("경로가 서버 상대 경로가 아니다 %q", d.FilePath)
	}
	if _, err := os.Stat(filepath.Join(svc.DocDir, d.FilePath)); err != nil {
		t.Fatal(err)
	}
	b, name, err := svc.ReadDoc(d)
	if err != nil || len(b) < 4 || string(b[:2]) != "PK" {
		t.Fatalf("HWPX(zip) 가 아님 err=%v", err)
	}
	if !strings.HasSuffix(name, ".hwpx") {
		t.Fatalf("이름 %q", name)
	}
	// 같은 문서를 다시 큐에 넣어도 고정본은 바뀌지 않는다
	if ok, _ := svc.QueueDoc(id, DocApproved); ok {
		t.Fatal("이미 있는 문서가 다시 대기로 등록됨")
	}
	if done, _ := svc.RunPendingDocs(10); done != 0 {
		t.Fatalf("고정본을 다시 만들었다 %d", done)
	}
}

func TestStoredDocIsFrozenAndHashChecked235(t *testing.T) {
	svc, head, staff := setup235(t)
	id := approvedLeave234(t, svc, head, staff, annualIn235("2026-08-13"))
	svc.RunPendingDocs(10)
	d, _ := svc.Doc(id, DocApproved)
	before, _, _ := svc.ReadDoc(d)
	// 서명(users.signature_path)을 바꿔도 보관본은 그대로다
	_, _ = svc.DB.Exec(`UPDATE users SET signature_path='data/uploads/signatures/none.png' WHERE user_id=?`, staff)
	after, _, err := svc.ReadDoc(d)
	if err != nil || string(before) != string(after) {
		t.Fatalf("보관본이 변했다 err=%v", err)
	}
	// 파일이 손상되면 해시 검사에서 걸린다
	if err := os.WriteFile(filepath.Join(svc.DocDir, d.FilePath), []byte("PKbroken"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.ReadDoc(d); err == nil {
		t.Fatal("손상된 파일을 그대로 내줬다")
	}
	// 경로 이탈 값은 읽지 않는다
	bad := *d
	bad.FilePath = "../../etc/passwd"
	if _, _, err := svc.ReadDoc(&bad); err == nil {
		t.Fatal("보관 폴더 밖 경로를 읽었다")
	}
}

func TestGenerationFailureDoesNotBreakApprovalAndRetries235(t *testing.T) {
	svc, head, staff := setup235(t)
	// 보관 폴더 자리에 파일을 둬 생성이 실패하게 한다
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	svc.DocDir = blocker
	id := approvedLeave234(t, svc, head, staff, annualIn235("2026-08-14")) // 승인은 성공해야 한다
	for i := 1; i <= DocMaxAttempts; i++ {
		_, failed := svc.RunPendingDocs(10)
		if failed != 1 {
			t.Fatalf("%d회차 실패 수 %d", i, failed)
		}
		d, _ := svc.Doc(id, DocApproved)
		want := "pending"
		if i == DocMaxAttempts {
			want = "failed"
		}
		if d.Attempts != i || d.Status != want || d.Error == "" {
			t.Fatalf("%d회차 %+v", i, d)
		}
	}
	if done, failed := svc.RunPendingDocs(10); done != 0 || failed != 0 {
		t.Fatalf("3회 실패 후에도 계속 시도한다 %d/%d", done, failed)
	}
	// 원인을 고치고 재생성하면 성공한다
	svc.DocDir = t.TempDir()
	if err := svc.RegenerateDoc(id, DocApproved); err != nil {
		t.Fatal(err)
	}
	svc.RunPendingDocs(10)
	if d, _ := svc.Doc(id, DocApproved); d.Status != "ok" {
		t.Fatalf("재생성 후 %+v", d)
	}
	if err := svc.RegenerateDoc(id, DocApproved); err == nil {
		t.Fatal("성공한 고정본을 다시 만들 수 있다")
	}
}

func TestCancelAddsCancelledDocKeepsApproved235(t *testing.T) {
	svc, head, staff := setup235(t)
	id := approvedLeave234(t, svc, head, staff, annualIn235("2026-08-19"))
	svc.RunPendingDocs(10)
	orig, _ := svc.Doc(id, DocApproved)
	origBytes, _, _ := svc.ReadDoc(orig)
	if _, err := svc.AdminCancel(headAct234(head), id, "관리자 취소 사유입니다", true); err != nil {
		t.Fatal(err)
	}
	c, _ := svc.Doc(id, DocCancelled)
	if c == nil || c.Status != "pending" {
		t.Fatalf("취소본 대기 %+v", c)
	}
	svc.RunPendingDocs(10)
	c, _ = svc.Doc(id, DocCancelled)
	if c.Status != "ok" || c.FilePath == orig.FilePath {
		t.Fatalf("취소본 %+v", c)
	}
	_, name, err := svc.ReadDoc(c)
	if err != nil || !strings.Contains(name, "_취소") {
		t.Fatalf("취소본 이름 %q err=%v", name, err)
	}
	after, _, err := svc.ReadDoc(orig)
	if err != nil || string(after) != string(origBytes) {
		t.Fatal("취소 후 승인본이 변했다")
	}
	// 취소 결재 경로로 취소돼도 같다(두 번 취소 시 중복 행 없음)
	if n := count234(t, svc, `SELECT COUNT(*) FROM leave_documents WHERE leave_req_id=?`, id); n != 2 {
		t.Fatalf("문서 행 %d", n)
	}
}

func TestApprovalWithoutTableStillApproves235(t *testing.T) {
	svc, head, staff := setup235(t)
	if _, err := svc.DB.Exec(`DROP TABLE leave_documents`); err != nil {
		t.Fatal(err)
	}
	approvedLeave234(t, svc, head, staff, annualIn235("2026-08-18")) // 보관 테이블이 없어도 승인은 된다
}

func TestSafeName235(t *testing.T) {
	if safeName("LR-abc_12") != "LR-abc_12" {
		t.Fatal("정상 id 변형됨")
	}
	for _, bad := range []string{"../x", "a/b", "한글", ""} {
		got := safeName(bad)
		if strings.ContainsAny(got, "/.\\") || got == "" {
			t.Fatalf("%q → %q", bad, got)
		}
	}
}
