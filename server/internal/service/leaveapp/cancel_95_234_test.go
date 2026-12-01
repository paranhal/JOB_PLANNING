package leaveapp

import (
	"strings"
	"testing"
	"time"

	"customer-support/internal/model"
	"customer-support/internal/service/approval"
	"customer-support/internal/service/leavecalc"
)

// 95-234: 지난 연차 취소·관리자 직접 취소·복구·업무 반영 해제·staff_leaves 충돌.

func setNow234(svc *Service, t time.Time) {
	svc.Now = func() time.Time { return t }
	svc.Eng.Now = svc.Now
}

func headAct234(head string) approval.Actor {
	return approval.Actor{UserID: head, OrgID: "O01", Role: model.RoleOrgAdmin, Name: "팀장"}
}

func staffAct234(staff string) approval.Actor {
	return approval.Actor{UserID: staff, OrgID: "O01", Role: model.RoleTech, Name: "직원"}
}

// approveNext 팀장의 결재함 첫 건을 승인한다.
func approveNext234(t *testing.T, svc *Service, head string) {
	t.Helper()
	inbox, err := svc.Eng.ListInbox("O01", head, svc.now().Format("2006-01-02"))
	if err != nil || len(inbox) == 0 {
		t.Fatalf("결재함 %d err=%v", len(inbox), err)
	}
	if err := svc.Eng.Approve(headAct234(head), inbox[0].RequestID, "", ""); err != nil {
		t.Fatal(err)
	}
}

func approvedLeave234(t *testing.T, svc *Service, head, staff string, in Input) string {
	t.Helper()
	id, err := svc.Submit(staffAct234(staff), in)
	if err != nil {
		t.Fatal(err)
	}
	approveNext234(t, svc, head)
	got, _ := svc.Get(id)
	if got.Status != "approved" {
		t.Fatalf("승인 상태 %s", got.Status)
	}
	return id
}

func register234(t *testing.T, svc *Service, staff string, minutes int, expires string) {
	t.Helper()
	led := svc.ledger()
	if err := led.Enable(staff, "O01", ""); err != nil {
		t.Fatal(err)
	}
	if err := led.AddOpening(staff, "2026-01-01", expires, minutes, "1"); err != nil {
		t.Fatal(err)
	}
}

func count234(t *testing.T, svc *Service, q string, args ...any) int {
	t.Helper()
	var n int
	if err := svc.DB.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestHalfDayFixedTimesInDocument234(t *testing.T) {
	svc, _, staff := testSvc(t)
	id, err := svc.Submit(staffAct234(staff), Input{TypeKey: leavecalc.TypeHalf, StartDate: "2026-08-12", HalfPart: "pm", StartTime: "09:00", EndTime: "10:00", Reason: "오후 반차"})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := svc.Get(id)
	if got.StartTime != "14:00" || got.EndTime != "18:00" || got.HalfPart != "pm" || got.WorkMinutes != 240 {
		t.Fatalf("저장된 시각 %+v", got)
	}
	pv, err := svc.Preview(staff, Input{TypeKey: leavecalc.TypeHalf, StartDate: "2026-08-13", HalfPart: "am", StartTime: "11:00"})
	if err != nil {
		t.Fatal(err)
	}
	if pv.NeedLabel != "0.5일" {
		t.Fatalf("미리보기 필요 일수 %q", pv.NeedLabel)
	}
	if sn := snapshotFrom(got, svc.now()); sn.HourStart == "" || sn.HourEnd == "" {
		t.Fatalf("근태허가원 시각 %+v", sn)
	}
}

func TestPastLeaveCancelNeedsConfirmAndRestores234(t *testing.T) {
	svc, head, staff := testSvc(t)
	register234(t, svc, staff, 480*5, "2026-12-31")
	id := approvedLeave234(t, svc, head, staff, Input{TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: "2026-08-14", EndDate: "2026-08-14", Reason: "연차"})
	if svc.ledger().UseNet(id) != 480 {
		t.Fatalf("차감 %d", svc.ledger().UseNet(id))
	}
	setNow234(svc, time.Date(2026, 8, 20, 10, 0, 0, 0, time.Local)) // 휴가가 지난 뒤
	if !svc.IsPast(mustGet234(t, svc, id)) {
		t.Fatal("지난 문서로 판정돼야 한다")
	}
	if err := svc.RequestCancel(staffAct234(staff), id, "", true); err == nil {
		t.Fatal("사유 없이 취소 신청됐다")
	}
	if err := svc.RequestCancel(staffAct234(staff), id, "실제로 쓰지 않음", false); err == nil || !strings.Contains(err.Error(), "확인") {
		t.Fatalf("확인 없이 지난 문서가 취소 신청됐다: %v", err)
	}
	if err := svc.RequestCancel(staffAct234(staff), id, "실제로 쓰지 않음", true); err != nil {
		t.Fatal(err)
	}
	if got := mustGet234(t, svc, id); got.Status != "approved" || got.CancelRequestID == "" {
		t.Fatalf("결재 중에는 원 문서가 유지돼야 한다 %+v", got)
	}
	approveNext234(t, svc, head) // 취소 결재 승인 → 자동 취소 처리
	got := mustGet234(t, svc, id)
	if got.Status != "cancelled" || got.CancelKind != "approval" || got.CancelBy != staff || got.CancelledAt == "" {
		t.Fatalf("취소 승인 뒤 %+v", got)
	}
	if svc.ledger().UseNet(id) != 0 {
		t.Fatalf("복구 뒤 차감 %d", svc.ledger().UseNet(id))
	}
	if count234(t, svc, `SELECT COUNT(*) FROM staff_leaves WHERE source_request_id=?`, id) != 0 {
		t.Fatal("업무 시스템 휴가 표시가 남아 있다")
	}
	if count234(t, svc, `SELECT COUNT(*) FROM leave_requests WHERE leave_req_id=?`, id) != 1 {
		t.Fatal("원 문서가 삭제됐다")
	}
}

func mustGet234(t *testing.T, svc *Service, id string) *Request {
	t.Helper()
	r, err := svc.Get(id)
	if err != nil || r == nil {
		t.Fatalf("get %v", err)
	}
	return r
}

func TestAdminCancelPreservesDocumentAndRestores234(t *testing.T) {
	svc, head, staff := testSvc(t)
	register234(t, svc, staff, 480*5, "2026-12-31")
	id := approvedLeave234(t, svc, head, staff, Input{TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: "2026-08-14", EndDate: "2026-08-14", Reason: "연차"})
	if _, err := svc.AdminCancel(headAct234(head), id, "짧음", false); err == nil {
		t.Fatal("5자 미만 사유가 통과했다")
	}
	exp, err := svc.AdminCancel(headAct234(head), id, "본인 요청으로 휴가 철회", false)
	if err != nil || exp != 0 {
		t.Fatalf("exp=%d err=%v", exp, err)
	}
	got := mustGet234(t, svc, id)
	if got.Status != "cancelled" || got.CancelKind != "admin" || got.CancelBy != head || got.CancelReason != "본인 요청으로 휴가 철회" || got.CancelledAt == "" {
		t.Fatalf("취소 정보 %+v", got)
	}
	if svc.ledger().UseNet(id) != 0 {
		t.Fatalf("복구 뒤 차감 %d", svc.ledger().UseNet(id))
	}
	if count234(t, svc, `SELECT COUNT(*) FROM leave_consumptions WHERE leave_req_id=? AND kind=?`, id, leavecalc.KindUse) == 0 {
		t.Fatal("차감 이력이 지워졌다(보존돼야 한다)")
	}
	if count234(t, svc, `SELECT COUNT(*) FROM staff_leaves WHERE source_request_id=?`, id) != 0 {
		t.Fatal("업무 시스템 휴가 표시가 남아 있다")
	}
	// 두 번 취소해도 중복 복구되지 않고, 이미 취소된 문서는 거부된다
	if _, err := svc.AdminCancel(headAct234(head), id, "다시 취소 시도", false); err == nil {
		t.Fatal("이미 취소된 문서가 다시 취소됐다")
	}
	for i := 0; i < 2; i++ {
		if err := svc.ledger().RestoreApproved(svc.DB, staff, id); err != nil {
			t.Fatal(err)
		}
	}
	if svc.ledger().UseNet(id) != 0 || count234(t, svc, `SELECT COUNT(*) FROM leave_consumptions WHERE leave_req_id=? AND kind=?`, id, leavecalc.KindRestore) != 1 {
		t.Fatalf("중복 복구 net=%d", svc.ledger().UseNet(id))
	}
}

func TestAdminCancelRejectsPendingAndPastNeedsConfirm234(t *testing.T) {
	svc, head, staff := testSvc(t)
	pid, err := svc.Submit(staffAct234(staff), Input{TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: "2026-08-14", EndDate: "2026-08-14", Reason: "결재 중"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AdminCancel(headAct234(head), pid, "결재 중 문서 취소", false); err == nil {
		t.Fatal("결재 중 문서가 직접 취소됐다")
	}
	approveNext234(t, svc, head)
	setNow234(svc, time.Date(2026, 8, 20, 10, 0, 0, 0, time.Local))
	if _, err := svc.AdminCancel(headAct234(head), pid, "지난 휴가 취소", false); err == nil {
		t.Fatal("확인 없이 지난 문서가 직접 취소됐다")
	}
	if _, err := svc.AdminCancel(headAct234(head), pid, "지난 휴가 취소", true); err != nil {
		t.Fatal(err)
	}
}

func TestAdminCancelClosesPendingCancelRequest234(t *testing.T) {
	svc, head, staff := testSvc(t)
	id := approvedLeave234(t, svc, head, staff, Input{TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: "2026-08-14", EndDate: "2026-08-14", Reason: "연차"})
	if err := svc.RequestCancel(staffAct234(staff), id, "취소 결재 중", false); err != nil {
		t.Fatal(err)
	}
	req := mustGet234(t, svc, id)
	if _, err := svc.AdminCancel(headAct234(head), id, "관리자가 먼저 처리", false); err != nil {
		t.Fatal(err)
	}
	ar, err := svc.Eng.GetRequest(req.CancelRequestID)
	if err != nil || ar.Status != approval.StatusWithdrawn {
		t.Fatalf("취소 결재 %v err=%v", ar.Status, err)
	}
	if mustGet234(t, svc, id).Status != "cancelled" {
		t.Fatal("문서가 취소되지 않았다")
	}
}

func TestCancelRestoresAbsenceHalfAndMultiDay234(t *testing.T) {
	svc, head, staff := testSvc(t)
	register234(t, svc, staff, 480, "2026-12-31") // 1일만 등록 → 3일 신청은 2일이 결근으로 넘어간다
	id := approvedLeave234(t, svc, head, staff, Input{TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: "2026-08-24", EndDate: "2026-08-26", Reason: "다일", AbsenceConsent: true})
	absNet := func() int {
		return count234(t, svc, `SELECT COALESCE(SUM(minutes),0) FROM leave_absence_records WHERE leave_req_id=?`, id)
	}
	if absNet() != 960 || svc.ledger().UseNet(id) != 480 {
		t.Fatalf("취소 전 결근=%d 차감=%d", absNet(), svc.ledger().UseNet(id))
	}
	if n := count234(t, svc, `SELECT COUNT(*) FROM staff_leaves WHERE source_request_id=?`, id); n != 3 {
		t.Fatalf("다일 반영 %d", n)
	}
	if _, err := svc.AdminCancel(headAct234(head), id, "결근 전환 건 취소", false); err != nil {
		t.Fatal(err)
	}
	if absNet() != 0 || svc.ledger().UseNet(id) != 0 {
		t.Fatalf("취소 후 결근=%d 차감=%d", absNet(), svc.ledger().UseNet(id))
	}
	if n := count234(t, svc, `SELECT COUNT(*) FROM staff_leaves WHERE source_request_id=?`, id); n != 0 {
		t.Fatalf("다일 반영 해제 %d", n)
	}
	// 반차: 새로 등록한 잔액에서 0.5일 차감 → 취소하면 원복
	register234Extra(t, svc, staff)
	hid := approvedLeave234(t, svc, head, staff, Input{TypeKey: leavecalc.TypeHalf, StartDate: "2026-09-01", HalfPart: "am", Reason: "반차"})
	if svc.ledger().UseNet(hid) != 240 {
		t.Fatalf("반차 차감 %d", svc.ledger().UseNet(hid))
	}
	if _, err := svc.AdminCancel(headAct234(head), hid, "반차 취소 확인", false); err != nil {
		t.Fatal(err)
	}
	if svc.ledger().UseNet(hid) != 0 {
		t.Fatalf("반차 복구 %d", svc.ledger().UseNet(hid))
	}
}

func register234Extra(t *testing.T, svc *Service, staff string) {
	t.Helper()
	if err := svc.ledger().AddOpening(staff, "2026-01-01", "2026-12-31", 480*3, "2"); err != nil {
		t.Fatal(err)
	}
}

func TestCancelExpiredGrantNotRestored234(t *testing.T) {
	svc, head, staff := testSvc(t)
	register234(t, svc, staff, 480*5, "2026-08-12") // 8/12 에 만료되는 발생분
	id := approvedLeave234(t, svc, head, staff, Input{TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: "2026-08-10", EndDate: "2026-08-10", Reason: "곧 만료되는 분"})
	setNow234(svc, time.Date(2026, 8, 20, 10, 0, 0, 0, time.Local)) // 발생분이 만료된 뒤
	exp, err := svc.AdminCancel(headAct234(head), id, "만료 뒤 취소", true)
	if err != nil {
		t.Fatal(err)
	}
	if exp != 480 {
		t.Fatalf("복구되지 않은 분 %d want 480", exp)
	}
	if count234(t, svc, `SELECT COUNT(*) FROM leave_consumptions WHERE leave_req_id=? AND kind=?`, id, leavecalc.KindRestore) != 0 {
		t.Fatal("만료된 발생분에 복구 기록이 들어갔다")
	}
	if svc.ledger().ExpiredUnrestored(id) != 480 {
		t.Fatalf("안내용 만료 분 %d", svc.ledger().ExpiredUnrestored(id))
	}
	if mustGet234(t, svc, id).Status != "cancelled" {
		t.Fatal("취소 상태가 아니다")
	}
}

func TestCancelUnregisteredNoError234(t *testing.T) {
	svc, head, staff := testSvc(t)
	id := approvedLeave234(t, svc, head, staff, Input{TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: "2026-08-14", EndDate: "2026-08-14", Reason: "미등록"})
	if _, err := svc.AdminCancel(headAct234(head), id, "미등록자 취소", false); err != nil {
		t.Fatal(err)
	}
	if mustGet234(t, svc, id).Status != "cancelled" {
		t.Fatal("미등록자 문서가 취소되지 않았다")
	}
}

func TestApproveStaffLeavesConflict234(t *testing.T) {
	svc, head, staff := testSvc(t)
	// 다른 원본(직접 입력)이 같은 날짜에 있으면 사유를 알리고 승인을 롤백한다
	if _, err := svc.DB.Exec(`INSERT INTO staff_leaves(leave_id,user_id,leave_date,leave_kind,note,created_by) VALUES ('MAN1',?,?,'annual','직접 입력 연차','x')`, staff, "2026-08-14"); err != nil {
		t.Fatal(err)
	}
	id, err := svc.Submit(staffAct234(staff), Input{TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: "2026-08-14", EndDate: "2026-08-14", Reason: "충돌"})
	if err == nil {
		inbox, _ := svc.Eng.ListInbox("O01", head, "2026-08-07")
		if len(inbox) == 0 {
			t.Fatal("결재함이 비었다")
		}
		aerr := svc.Eng.Approve(headAct234(head), inbox[0].RequestID, "", "")
		if aerr == nil || !strings.Contains(aerr.Error(), "이미 다른 휴가") {
			t.Fatalf("충돌 사유 안내 %v", aerr)
		}
		if got := mustGet234(t, svc, id); got.Status == "approved" {
			t.Fatal("롤백되지 않았다")
		}
	} else if !strings.Contains(err.Error(), "겹") && !strings.Contains(err.Error(), "이미") {
		t.Fatalf("상신 오류 %v", err)
	}
	// 같은 문서에서 이미 만들어진 행은 건너뛰어 승인이 막히지 않는다
	id2, err := svc.Submit(staffAct234(staff), Input{TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: "2026-08-18", EndDate: "2026-08-18", Reason: "같은 문서"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DB.Exec(`INSERT INTO staff_leaves(leave_id,user_id,leave_date,leave_kind,note,created_by,source_request_id) VALUES ('SAME1',?,?,'annual','같은 문서',?,?)`, staff, "2026-08-18", staff, id2); err != nil {
		t.Fatal(err)
	}
	approveNext234(t, svc, head)
	if mustGet234(t, svc, id2).Status != "approved" {
		t.Fatal("같은 원본이라 건너뛰어야 한다")
	}
	if n := count234(t, svc, `SELECT COUNT(*) FROM staff_leaves WHERE user_id=? AND leave_date='2026-08-18'`, staff); n != 1 {
		t.Fatalf("행 수 %d", n)
	}
}
