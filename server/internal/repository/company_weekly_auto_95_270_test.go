package repository

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"customer-support/internal/model"
)

func setup270(t *testing.T) *StatsRepo {
	t.Helper()
	db, err := InitDB(filepath.Join(t.TempDir(), "cw270.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ex := func(q string, a ...interface{}) {
		t.Helper()
		if _, err := db.Exec(q, a...); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	for _, o := range [][2]string{{"O02", "미디어사업팀"}, {"O05", "사업관리팀"}} {
		ex(`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,short_name,is_active,sort_order) VALUES(?,?,?,?,1,9)`, o[0], o[0], o[1], o[1])
	}
	ex(`INSERT INTO work_projects(project_id,name,status,org_id) VALUES
		('P-A','관리팀 자체사업','active','O05'),
		('P-FOR','제민천 2차 자동화사업','active','O02'),
		('P-FOR1','제민천 자동화사업','active','O02')`)
	// 실적 주 2026-08-10~08-16 (anchor 08-17)
	ex(`INSERT INTO work_tasks(task_id,work_type,title,description,status,project_id,org_id,complete_date,work_date,due_date,assignee,category_code) VALUES
		('T-PROJ','admin','착공서류','착공서류 작성 및 제출\n두 번째 줄','complete','P-A','O05','2026-08-11','2026-08-11','2026-08-11','관리담당',NULL),
		('T-NOPRJ','admin','사업없는일업무','','complete',NULL,'O05','2026-08-11','2026-08-11','2026-08-11','관리담당',NULL),
		('T-FORX','support','자재입고 및 검수','- 자재 검수 확인','complete','P-FOR','O05','2026-08-12','2026-08-12','2026-08-12','관리담당',NULL),
		('T-TAG','admin','경영지원 업무','1. 은행업무','complete',NULL,'O05','2026-08-12','2026-08-12','2026-08-12','관리담당','mgmt'),
		('T-S1','admin','일일업무','회계전표 처리','complete',NULL,'O05','2026-08-10','2026-08-10','2026-08-10','관리담당',NULL),
		('T-S2','admin','일일업무','회계전표 처리','complete',NULL,'O05','2026-08-11','2026-08-11','2026-08-11','관리담당',NULL),
		('T-S3','admin','일일업무','회계전표 처리','complete',NULL,'O05','2026-08-12','2026-08-12','2026-08-12','관리담당',NULL),
		('T-S4','admin','일일업무','자금결제요청서 작성','complete',NULL,'O05','2026-08-13','2026-08-13','2026-08-13','관리담당',NULL),
		('T-S5','admin','일일업무','가결산','complete',NULL,'O05','2026-08-14','2026-08-14','2026-08-14','관리담당',NULL),
		('T-O02','admin','타조직업무','x','complete','P-FOR1','O02','2026-08-12','2026-08-12','2026-08-12','미디어담당',NULL),
		('T-TEST','admin','테스트','x','complete',NULL,'O05','2026-08-12','2026-08-12','2026-08-12','관리담당',NULL)`)
	ex(`UPDATE work_tasks SET is_test=1 WHERE task_id='T-TEST'`)
	return NewStatsRepo(db)
}

var anchor270 = time.Date(2026, 8, 17, 0, 0, 0, 0, time.Local)

func rowByKeyPrefix(d model.CompanyWeeklyDraft, prefix string) *model.CompanyWeeklyRow {
	for i := range d.Rows {
		if strings.HasPrefix(d.Rows[i].RowKey, prefix) {
			return &d.Rows[i]
		}
	}
	return nil
}

func autoTexts(r *model.CompanyWeeklyRow) string {
	var s []string
	for _, l := range r.AutoDone {
		s = append(s, l.Text)
	}
	return strings.Join(s, "\n")
}

// 행이 0개인 조직: 사업 있는 업무(행 없음)·타 조직 사업·사업 없는 업무·분류 업무가 모두 가상 행으로 자동 반영된다.
func TestAutoVirtualRows270(t *testing.T) {
	r := setup270(t)
	d, err := r.BuildCompanyWeeklyDraftOrg(anchor270, "O05")
	if err != nil {
		t.Fatal(err)
	}
	pa := rowByKeyPrefix(d, "PRJ-O05-P-A")
	pf := rowByKeyPrefix(d, "PRJ-O05-P-FOR")
	un := rowByKeyPrefix(d, "ACT-unlinked-O05")
	tag := rowByKeyPrefix(d, "ACT-mgmt")
	if pa == nil || pf == nil || un == nil || tag == nil {
		t.Fatalf("가상 행 누락 pa=%v pf=%v un=%v tag=%v rows=%d", pa != nil, pf != nil, un != nil, tag != nil, len(d.Rows))
	}
	if rowByKeyPrefix(d, "PRJ-O05-P-FOR1") != nil {
		t.Fatal("다른 조직 업무만 있는 사업은 행을 만들면 안 된다")
	}
	// 5-2: 업무명 — 내용 첫 줄
	if !strings.Contains(autoTexts(pa), "착공서류 — 착공서류 작성 및 제출") {
		t.Fatalf("사업 행 줄 문구 %q", autoTexts(pa))
	}
	if !strings.Contains(autoTexts(pf), "자재입고 및 검수 — 자재 검수 확인") {
		t.Fatalf("타 조직 사업 행 줄 문구 %q", autoTexts(pf))
	}
	if strings.Contains(pf.DisplayName, "O02") || pf.DisplayName != "제민천 2차 자동화사업" {
		t.Fatalf("타 조직 사업 행 제목 %q", pf.DisplayName)
	}
	if got := autoTexts(tag); !strings.Contains(got, "경영지원 업무 — 은행업무") {
		t.Fatalf("분류 행 줄 문구 %q", got)
	}
	// 같은 업무명·같은 내용 3건만 1줄(×3), 내용이 다른 2건은 각각 별도 줄
	ut := autoTexts(un)
	if strings.Count(ut, "일일업무") != 3 || !strings.Contains(ut, "일일업무 — 회계전표 처리 ×3") ||
		!strings.Contains(ut, "일일업무 — 자금결제요청서 작성") || !strings.Contains(ut, "일일업무 — 가결산") {
		t.Fatalf("기타 업무 줄 %q", ut)
	}
	if !strings.Contains(ut, "사업없는일업무") || strings.Contains(ut, "테스트") || strings.Contains(ut, "타조직업무") {
		t.Fatalf("기타 업무 대상 %q", ut)
	}
	if len(d.Unassigned) != 0 {
		t.Fatalf("자동 반영 뒤 미포함이 남았다: %+v", d.Unassigned)
	}
	// 타 조직(O02) 보고서에는 O05 업무가 섞이지 않는다.
	d2, err := r.BuildCompanyWeeklyDraftOrg(anchor270, "O02")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range d2.Rows {
		if strings.Contains(autoTexts(&row), "자재입고") || strings.Contains(autoTexts(&row), "착공서류") {
			t.Fatalf("O02 보고서에 O05 업무가 섞였다: %s", autoTexts(&row))
		}
	}
	if rowByKeyPrefix(d2, "PRJ-O02-P-FOR1") == nil || rowByKeyPrefix(d2, "PRJ-O02-P-FOR1").ProjectID != "P-FOR1" {
		t.Fatal("O02 는 자기 업무가 있는 사업(P-FOR1)에만 행이 생겨야 한다")
	}
}

// 조직별 N = M + K 가 항상 성립하고, 반영되지 않은 건은 사유가 붙는다.
func TestWeeklyCoverageNMK270(t *testing.T) {
	r := setup270(t)
	for _, org := range []string{"O05", "O02"} {
		c, err := r.WeeklyCoverageFor(anchor270, org)
		if err != nil {
			t.Fatal(err)
		}
		if c.N != c.M+c.K || c.K != len(c.NotReflected) {
			t.Fatalf("%s N=%d M=%d K=%d list=%d", org, c.N, c.M, c.K, len(c.NotReflected))
		}
		sum := 0
		for _, v := range c.ByReason {
			sum += v
		}
		if sum != c.K {
			t.Fatalf("%s 사유 합 %d ≠ K %d", org, sum, c.K)
		}
	}
	c, _ := r.WeeklyCoverageFor(anchor270, "O05")
	if c.N != 10 || c.K != 1 || c.ByReason[CoverageReasonTest] != 1 {
		t.Fatalf("O05 N=%d M=%d K=%d %v", c.N, c.M, c.K, c.ByReason)
	}
	// 자동 반영 전(종전 산식)이라면 K 가 컸을 것 — 수동 산식과 비교
	man, _ := r.BuildCompanyWeeklyDraftOrgManual(anchor270, "O05")
	if len(man.Unassigned) < 8 {
		t.Fatalf("종전 산식은 미포함이 많아야 한다: %d", len(man.Unassigned))
	}
}

// 확정 시 가상 행이 실제 행으로 저장되고(키 유지), 다시 해도 중복 없이, 숨긴 줄이 유지된다.
func TestMaterializeVirtualRowsIdempotent270(t *testing.T) {
	r := setup270(t)
	d, _ := r.BuildCompanyWeeklyDraftOrg(anchor270, "O05")
	doc := CompanyWeeklyDoc{Rows: map[string]CompanyWeeklySavedRow{}}
	key := rowByKeyPrefix(d, "PRJ-O05-P-A").RowKey
	doc.Rows[key] = CompanyWeeklySavedRow{HiddenDone: []string{"task:T-PROJ"}}
	if err := r.UpsertCompanyWeeklyReport("O05", d.Period.Anchor, d.Period.SheetNameDefault, EncodeCompanyWeeklyDoc(doc), "t", CompanyWeeklyUpsertSave); err != nil {
		t.Fatal(err)
	}
	n1, err := r.MaterializeVirtualWeeklyRows("O05", d)
	if err != nil || n1 != 3 {
		t.Fatalf("1차 저장 n=%d err=%v", n1, err)
	}
	n2, err := r.MaterializeVirtualWeeklyRows("O05", d)
	if err != nil || n2 != 0 {
		t.Fatalf("2차 저장은 멱등이어야 한다 n=%d err=%v", n2, err)
	}
	var cnt int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM weekly_report_rows WHERE org_id='O05'`).Scan(&cnt); err != nil || cnt != 3 {
		t.Fatalf("행 수 %d %v", cnt, err)
	}
	d2, err := r.BuildCompanyWeeklyDraftOrg(anchor270, "O05")
	if err != nil {
		t.Fatal(err)
	}
	pa := rowByKeyPrefix(d2, "PRJ-O05-P-A")
	if pa == nil || pa.RowKey != key {
		t.Fatal("확정 뒤에도 같은 키의 행이어야 한다")
	}
	dup := 0
	for _, row := range d2.Rows {
		if row.ProjectID == "P-A" {
			dup++
		}
	}
	if dup != 1 {
		t.Fatalf("사업 행이 중복됐다 %d", dup)
	}
	rep, _ := r.GetCompanyWeeklyReport("O05", d.Period.Anchor)
	got := ParseCompanyWeeklyDoc(rep.ContentJSON)
	if len(got.Rows[key].HiddenDone) != 1 {
		t.Fatalf("숨긴 줄이 유지되지 않았다 %+v", got.Rows[key])
	}
	// 사용자가 행을 비활성으로 두면 가상 행으로 되살리지 않는다.
	if err := r.SetWeeklyReportRowActive("O05", key, false); err != nil {
		t.Fatal(err)
	}
	d3, _ := r.BuildCompanyWeeklyDraftOrg(anchor270, "O05")
	if rowByKeyPrefix(d3, "PRJ-O05-P-A") != nil {
		t.Fatal("비활성 행이 가상 행으로 되살아났다")
	}
}
