package repository

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"customer-support/internal/model"
)

// 95-266: 도서관 외 조직(지원 조직 포함)의 주간보고 취합.
func seed266(t *testing.T) *StatsRepo {
	t.Helper()
	db, err := InitDB(filepath.Join(t.TempDir(), "cw-266.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, o := range [][2]string{{"O02", "미디어사업팀"}, {"O03", "SI사업팀"}, {"O05", "사업관리팀"}, {"O06", "전략기획팀"}} {
		mustExec(t, db, `INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,short_name,is_active,sort_order) VALUES(?,?,?,?,1,9)`, o[0], o[0], o[1], o[1])
	}
	mustExec(t, db, `INSERT INTO work_projects(project_id,name,status,org_id) VALUES
		('P-MEDIA','미디어사업','active','O02'),('P-SI','SI사업','active','O03'),
		('P-STR1','전략사업1','active','O06'),('P-STR2','전략사업2','active','O06')`)
	mustExec(t, db, `INSERT INTO work_tasks(task_id,work_type,title,status,project_id,org_id,complete_date,work_date,due_date,assignee) VALUES
		('T-SI','admin','SI행정','complete','P-SI','O03','2026-08-12','2026-08-12','2026-08-12','SI담당'),
		('T-MEDIA','admin','미디어행정','complete','P-MEDIA','O02','2026-08-12','2026-08-12','2026-08-12','미디어담당'),
		('T-SUP','support','사업관리지원','complete','P-MEDIA','O05','2026-08-12','2026-08-12','2026-08-12','관리담당'),
		('T-NOPRJ','admin','사업없는일','complete',NULL,'O05','2026-08-12','2026-08-12','2026-08-12','관리담당')`)
	mustExec(t, db, `INSERT INTO weekly_report_rows(row_key,sheet_row,display_name,row_kind,project_id,org_id,activity_kind,is_active,sort_order) VALUES
		('WR-SI',20,'SI사업','project','P-SI','O03','',1,0),
		('WR-MEDIA',20,'미디어사업','project','P-MEDIA','O02','',1,0)`)
	return NewStatsRepo(db)
}

func draft266(t *testing.T, r *StatsRepo, org string) model.CompanyWeeklyDraft {
	t.Helper()
	a, _ := time.ParseInLocation("2006-01-02", "2026-08-17", time.Local)
	d, err := r.BuildCompanyWeeklyDraftOrg(a, org)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func allText266(d model.CompanyWeeklyDraft) string {
	var b strings.Builder
	for _, r := range d.Rows {
		b.WriteString(r.PrevText + "\n" + r.PlanText + "\n")
	}
	return b.String()
}

func TestWeekly266_OrgRowsAggregateOwnTasksOnly(t *testing.T) {
	r := seed266(t)
	si := allText266(draft266(t, r, "O03"))
	if !strings.Contains(si, "SI행정") || strings.Contains(si, "미디어행정") || strings.Contains(si, "사업관리지원") {
		t.Fatalf("SI 보고서 취합이 틀림: %q", si)
	}
	md := allText266(draft266(t, r, "O02"))
	if !strings.Contains(md, "미디어행정") || strings.Contains(md, "사업관리지원") || strings.Contains(md, "SI행정") {
		t.Fatalf("미디어 보고서에 지원 조직·타 조직 업무가 섞임: %q", md)
	}
	if d := draft266(t, r, "O03"); d.NoRegisteredRows {
		t.Fatal("행이 있는 조직은 NoRegisteredRows 가 아니어야 함")
	}
}

func TestWeekly266_SupportOrgForeignProjectRowAdd(t *testing.T) {
	r := seed266(t)
	d := draft266(t, r, "O05")
	if len(d.UnassignedForeign) != 1 || d.UnassignedForeign[0].ProjectID != "P-MEDIA" || d.UnassignedForeignTaskN != 1 {
		t.Fatalf("행 없는 타 조직 사업 목록이 틀림: %+v", d.UnassignedForeign)
	}
	if len(d.UnassignedNoProject) != 1 {
		t.Fatalf("사업 없는 업무 1건 기대: %d", len(d.UnassignedNoProject))
	}
	// 확인 없이는 추가되지 않는다.
	res, err := r.AddWeeklyReportRowsFromProjects("O05", []string{"P-MEDIA"}, false)
	if err != nil || len(res) != 1 || res[0].Err == "" {
		t.Fatalf("타 조직 사업은 확인 필요: %+v %v", res, err)
	}
	res, err = r.AddWeeklyReportRowsFromProjects("O05", []string{"P-MEDIA"}, true)
	if err != nil || res[0].Action != "inserted" {
		t.Fatalf("추가 실패: %+v %v", res, err)
	}
	d = draft266(t, r, "O05")
	if d.UnassignedForeignTaskN != 0 || !strings.Contains(allText266(d), "사업관리지원") {
		t.Fatalf("행 추가 후 O05 업무가 행에 모여야 함: %+v / %q", d.UnassignedForeign, allText266(d))
	}
	// 소유 조직 보고서에는 섞이지 않는다(격리).
	if md := allText266(draft266(t, r, "O02")); strings.Contains(md, "사업관리지원") {
		t.Fatalf("O05 업무가 미디어 보고서에 섞임: %q", md)
	}
	// 멱등
	res, _ = r.AddWeeklyReportRowsFromProjects("O05", []string{"P-MEDIA"}, true)
	if res[0].Action != "exists" {
		t.Fatalf("재실행은 exists 여야 함: %+v", res)
	}
}

func TestWeekly266_ZeroRowOrgBulkAddAndUnlinkedRow(t *testing.T) {
	r := seed266(t)
	d := draft266(t, r, "O06")
	if !d.NoRegisteredRows || len(d.AddableProjects) != 2 {
		t.Fatalf("행 없는 조직 안내 기대: %+v", d.AddableProjects)
	}
	res, err := r.AddWeeklyReportRowsFromProjects("O06", []string{"P-STR1", "P-STR2"}, false)
	if err != nil || len(res) != 2 || res[0].Action != "inserted" || res[1].Action != "inserted" {
		t.Fatalf("일괄 추가 실패: %+v %v", res, err)
	}
	again, _ := r.AddWeeklyReportRowsFromProjects("O06", []string{"P-STR1", "P-STR2"}, false)
	if again[0].Action != "exists" || again[1].Action != "exists" {
		t.Fatalf("멱등 아님: %+v", again)
	}
	rows, _ := r.ListWeeklyReportRowsOrg("O06", false)
	if len(rows) != 2 {
		t.Fatalf("행 2개 기대: %d", len(rows))
	}
	if d := draft266(t, r, "O06"); d.NoRegisteredRows {
		t.Fatal("추가 후에는 안내가 사라져야 함")
	}

	// 기타 업무 행: O05 의 사업 없는 업무가 모인다. 멱등.
	if _, created, err := r.EnsureWeeklyUnlinkedRow("O05"); err != nil || !created {
		t.Fatalf("기타 업무 행 생성 실패: %v %v", created, err)
	}
	if _, created, _ := r.EnsureWeeklyUnlinkedRow("O05"); created {
		t.Fatal("두 번째 호출은 새로 만들지 않아야 함")
	}
	d5 := draft266(t, r, "O05")
	if len(d5.UnassignedNoProject) != 0 || !strings.Contains(allText266(d5), "사업없는일") {
		t.Fatalf("기타 업무 행에 사업 없는 업무가 모여야 함: noProject=%d %q", len(d5.UnassignedNoProject), allText266(d5))
	}
}
