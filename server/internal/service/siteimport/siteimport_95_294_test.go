package siteimport_test

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"customer-support/internal/appclock"
	"customer-support/internal/model"
	"customer-support/internal/repository"
	"customer-support/internal/service"
	"customer-support/internal/service/mntdelete"
	"customer-support/internal/service/siteimport"
)

type fixture struct {
	db   *sql.DB
	repo *repository.MaintenanceRepo
	prev *model.MaintenancePlan
	next *model.MaintenancePlan
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, db *sql.DB, q string, args ...interface{}) int {
	t.Helper()
	var n int
	must(t, db.QueryRow(q, args...).Scan(&n))
	return n
}

// 2026년: 사업 A(c1,c2), 사업 B(c1), 사업 미지정(c3). 사업 A 사이트에만 있는 c4, 다른 조직 c9.
func newFixture(t *testing.T) fixture {
	t.Helper()
	t.Cleanup(appclock.SetFixed(time.Date(2026, 12, 31, 9, 0, 0, 0, time.Local)))
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "s.db"))
	must(t, err)
	t.Cleanup(func() { db.Close() })
	for _, c := range [][3]string{{"c1", "가나도서관", "O01"}, {"c2", "다라도서관", "O01"}, {"c3", "마바도서관", "O01"}, {"c4", "사아도서관", "O01"}, {"c9", "타조직도서관", "O03"}} {
		_, err := db.Exec(`INSERT INTO customers (customer_id, org_name, official_name, is_active, org_id) VALUES (?,?,?,1,?)`, c[0], c[1], c[1], c[2])
		must(t, err)
	}
	repo := repository.NewMaintenanceRepo(db)
	for _, id := range []string{"c1", "c2", "c3", "c4"} {
		must(t, repo.UpsertSiteConfig(&model.MaintenanceSiteConfig{CustomerID: id, ShortName: id, Region: "세종", HasKlas: true, InspectionCycle: "monthly"}))
	}
	_, err = db.Exec(`INSERT INTO work_projects(project_id,name,plan_year,status,org_id) VALUES
		('PA','2026년 사업A',2026,'active','O01'),('PB','사업B',2026,'active','O01'),('PX','타조직 사업',2027,'active','O03')`)
	must(t, err)
	_, err = db.Exec(`INSERT INTO project_sites(id, project_id, customer_id, site_name, org_id) VALUES ('s4','PA','c4','사아도서관','O01')`)
	must(t, err)
	prev, err := repo.CreatePlanForOrg("O01", 2026, "2026")
	must(t, err)
	for _, v := range [][3]string{{"c1", "PA", "2026-11-10"}, {"c2", "PA", "2026-11-11"}, {"c1", "PB", "2026-11-12"}, {"c3", "", "2026-11-13"}} {
		must(t, repo.InsertVisitFull(model.MaintenanceVisit{PlanID: prev.PlanID, VisitDate: v[2], CustomerID: v[0], ProjectID: v[1], ProductType: "KLAS", Assignee: "점검자"}))
	}
	next, err := repo.CreatePlanForOrg("O01", 2027, "2027")
	must(t, err)
	return fixture{db, repo, prev, next}
}

func byKey(list []siteimport.Candidate) map[string]siteimport.Candidate {
	m := map[string]siteimport.Candidate{}
	for _, c := range list {
		m[c.Key] = c
	}
	return m
}

func rowsOf(list []siteimport.Candidate, dest map[string]string) []repository.SiteImportRow {
	var out []repository.SiteImportRow
	for _, c := range list {
		if c.Checked {
			out = append(out, repository.SiteImportRow{DestProject: dest[c.SourceProject], CustomerID: c.CustomerID, Products: c.Products, Cycle: c.Cycle, Label: c.Name})
		}
	}
	return out
}

func importAB(t *testing.T, f fixture) repository.SiteImportResult {
	t.Helper()
	cands, err := siteimport.Preview(f.repo, "O01", 2026, []string{"PA", "PB"}, nil)
	must(t, err)
	res, err := f.repo.ApplySiteImport(repository.SiteImportPlan{OrgID: "O01", Year: 2027, Source: "prev_year", Actor: "t",
		NewProjects: map[string]repository.SiteImportNewProject{"A": {Name: "2027년 사업A", TemplateID: "PA"}, "B": {Name: "2027년 사업B"}},
		Rows:        rowsOf(cands, map[string]string{"PA": "A", "PB": "B"})})
	must(t, err)
	return res
}

func TestPreview_sourcesAndDefaults(t *testing.T) {
	f := newFixture(t)
	sources, err := siteimport.Sources(f.repo, "O01", 2026)
	must(t, err)
	var ids []string
	for _, s := range sources {
		ids = append(ids, s.ID)
	}
	if len(ids) != 3 || ids[2] != siteimport.Unassigned {
		t.Fatalf("sources %v", ids)
	}
	cands, err := siteimport.Preview(f.repo, "O01", 2026, []string{"PA", "PB", "none"}, nil)
	must(t, err)
	m := byKey(cands)
	if !m["s|PA|c1"].Checked || !m["s|PB|c1"].Checked || !m["s|PA|c2"].Checked {
		t.Fatalf("점검 이력은 기본 선택: %+v", m)
	}
	if c := m["s|PA|c4"]; c.Checked || c.Status != "방문 이력 없음" || len(c.Products) != 1 || c.Products[0] != "KLAS" {
		t.Fatalf("이력 없는 사이트 %+v", c)
	}
	if c, ok := m["s|none|c3"]; !ok || c.Checked {
		t.Fatalf("사업 미지정은 기본 해제 %+v", c)
	}
}

func TestApply_perProjectAndIdempotent(t *testing.T) {
	f := newFixture(t)
	res := importAB(t, f)
	if res.Added != 3 || len(res.Projects) != 2 {
		t.Fatalf("등록 %+v", res)
	}
	again := importAB(t, f)
	if again.Added != 0 || len(again.Projects) != 0 || len(again.Skipped) != 3 {
		t.Fatalf("재실행 %+v", again)
	}
	if n := count(t, f.db, `SELECT COUNT(*) FROM project_site_mnt_items`); n != 3 {
		t.Fatalf("items %d", n)
	}
	if n := count(t, f.db, `SELECT COUNT(*) FROM work_projects WHERE plan_year=2027 AND org_id='O01' AND project_id NOT LIKE 'WPSEED%'`); n != 2 {
		t.Fatalf("projects %d", n)
	}
	if n := count(t, f.db, `SELECT COUNT(*) FROM maintenance_visits WHERE plan_id=?`, f.next.PlanID); n != 0 {
		t.Fatalf("가져오기는 방문을 만들지 않는다 %d", n)
	}
	cands, err := siteimport.Preview(f.repo, "O01", 2026, []string{"PA"}, map[string]string{"PA": res.Projects[0]})
	must(t, err)
	if c := byKey(cands)["s|PA|c1"]; !c.Disabled || c.Status != "이미 있음" {
		t.Fatalf("이미 있음 %+v", c)
	}
}

func TestApply_rollbackAndIsolation(t *testing.T) {
	f := newFixture(t)
	base := repository.SiteImportPlan{OrgID: "O01", Year: 2027, Source: "excel",
		NewProjects: map[string]repository.SiteImportNewProject{"A": {Name: "새 사업"}}}
	for name, bad := range map[string]repository.SiteImportRow{
		"타 조직 고객": {DestProject: "A", CustomerID: "c9"},
		"타 조직 사업": {DestProject: "PX", CustomerID: "c2"},
		"날짜 역전":   {DestProject: "A", CustomerID: "c2", Contract: repository.SiteImportContract{StartDate: "2027-02-01", EndDate: "2027-01-01"}},
		"전년 사업":   {DestProject: "PA", CustomerID: "c2"},
	} {
		p := base
		p.Rows = []repository.SiteImportRow{{DestProject: "A", CustomerID: "c1", Products: []string{"KLAS"}}, bad}
		if _, err := f.repo.ApplySiteImport(p); err == nil {
			t.Fatalf("%s: 거부해야 한다", name)
		}
		if n := count(t, f.db, `SELECT COUNT(*) FROM work_projects WHERE plan_year=2027 AND org_id='O01' AND project_id NOT LIKE 'WPSEED%'`) + count(t, f.db, `SELECT COUNT(*) FROM project_site_mnt_items`); n != 0 {
			t.Fatalf("%s: 롤백 안 됨 %d", name, n)
		}
	}
}

func TestAutoAssign_registeredOnlyPerProject(t *testing.T) {
	f := newFixture(t)
	before, err := f.repo.ListUnassignedMonthSlots(f.next.PlanID, 2027, 1)
	must(t, err)
	if len(before) != 4 {
		t.Fatalf("등록 전에는 기존과 같다: %d", len(before))
	}
	importAB(t, f)
	slots, err := f.repo.ListUnassignedMonthSlots(f.next.PlanID, 2027, 1)
	must(t, err)
	if len(slots) != 3 {
		t.Fatalf("대기 목록 %+v", slots)
	}
	_, err = service.AutoGenerateMaintenanceWithOrder(f.repo, f.next.PlanID, "", 2027, 1)
	must(t, err)
	if n := count(t, f.db, `SELECT COUNT(*) FROM maintenance_visits WHERE plan_id=?`, f.next.PlanID); n != 3 {
		t.Fatalf("방문 %d", n)
	}
	if n := count(t, f.db, `SELECT COUNT(*) FROM maintenance_visits WHERE plan_id=? AND customer_id='c1' AND COALESCE(project_id,'')!=''`, f.next.PlanID); n != 2 {
		t.Fatalf("같은 사이트도 사업마다 1건: %d", n)
	}
	if n := count(t, f.db, `SELECT COUNT(*) FROM maintenance_visits WHERE plan_id=? AND customer_id IN ('c3','c4')`, f.next.PlanID); n != 0 {
		t.Fatalf("제외 사이트가 배정됨 %d", n)
	}
	if n, err := f.repo.CountDuplicateDrops(f.next.PlanID, 2027, 1); err != nil || n != 0 {
		t.Fatalf("사업이 다르면 중복이 아니다 n=%d err=%v", n, err)
	}
	_, err = service.AutoGenerateMaintenanceWithOrder(f.repo, f.next.PlanID, "", 2027, 1)
	must(t, err)
	if n := count(t, f.db, `SELECT COUNT(*) FROM maintenance_visits WHERE plan_id=?`, f.next.PlanID); n != 3 {
		t.Fatalf("다시 배정해도 %d", n)
	}
	left, err := f.repo.ListUnassignedMonthSlots(f.next.PlanID, 2027, 1)
	must(t, err)
	if len(left) != 0 {
		t.Fatalf("남은 대기 %+v", left)
	}
}

func visitID(t *testing.T, f fixture, plan, customer string) string {
	t.Helper()
	var id string
	must(t, f.db.QueryRow(`SELECT visit_id FROM maintenance_visits WHERE plan_id=? AND customer_id=? LIMIT 1`, plan, customer).Scan(&id))
	return id
}

func TestDelete_policiesAndBoundary(t *testing.T) {
	f := newFixture(t)
	add := func(plan, cust, date string, auto bool) {
		must(t, f.repo.InsertVisitFull(model.MaintenanceVisit{PlanID: plan, VisitDate: date, CustomerID: cust, ProductType: "KLAS", AutoGenerated: auto}))
	}
	add(f.next.PlanID, "c1", "2027-01-05", true)
	add(f.next.PlanID, "c2", "2027-01-06", true)
	add(f.next.PlanID, "c3", "2027-01-07", false)
	add(f.next.PlanID, "c4", "2027-01-08", true)
	_, err := f.db.Exec(`UPDATE maintenance_visits SET completed=1 WHERE plan_id=? AND customer_id='c4'`, f.next.PlanID)
	must(t, err)
	_, err = f.db.Exec(`UPDATE maintenance_visits SET notes='확인함' WHERE plan_id=? AND customer_id='c2'`, f.next.PlanID)
	must(t, err)
	filter := mntdelete.Filter{PlanID: f.next.PlanID, Year: 2027, Month: 1}

	// 12월 31일: 1월은 다음 달이라 완료·조치 기록만 보호한다.
	items, err := mntdelete.Preview(f.repo, filter, mntdelete.PolicyDefault)
	must(t, err)
	can := 0
	for _, it := range items {
		if it.Deletable {
			can++
		}
	}
	if len(items) != 4 || can != 2 {
		t.Fatalf("연말 미리보기 %d/%d %+v", can, len(items), items)
	}

	// 1월: 당월은 기본 보호, draft_auto 만 자동 배정분을 지운다.
	t.Cleanup(appclock.SetFixed(time.Date(2027, 1, 1, 9, 0, 0, 0, time.Local)))
	res, err := mntdelete.Delete(f.repo, filter, mntdelete.PolicyDefault, nil, "")
	must(t, err)
	if res.Deleted != 0 {
		t.Fatalf("당월 기본 보호 %+v", res)
	}
	if _, err := mntdelete.Delete(f.repo, filter, mntdelete.PolicyDraftAuto, nil, " "); err == nil {
		t.Fatal("사유 없이 당월 삭제")
	}
	other := visitID(t, f, f.prev.PlanID, "c1")
	res, err = mntdelete.Delete(f.repo, filter, mntdelete.PolicyDraftAuto, []string{visitID(t, f, f.next.PlanID, "c1"), visitID(t, f, f.next.PlanID, "c2"), other}, "잘못 만듦")
	must(t, err)
	if res.Deleted != 1 || res.Skipped != 1 {
		t.Fatalf("draft_auto %+v", res)
	}
	if n := count(t, f.db, `SELECT COUNT(*) FROM maintenance_visits WHERE visit_id=?`, other); n != 1 {
		t.Fatal("조건 밖 방문을 지움")
	}
	if n := count(t, f.db, `SELECT COUNT(*) FROM work_tasks WHERE source_type='maintenance' AND source_id=?`, res.IDs[0]); n != 0 {
		t.Fatal("연결 업무가 남음")
	}
	if n := count(t, f.db, `SELECT COUNT(*) FROM maintenance_site_config`); n != 4 {
		t.Fatalf("사이트 설정 %d", n)
	}

	// 2월: 1월은 지난달이라 어떤 정책으로도 못 지운다.
	t.Cleanup(appclock.SetFixed(time.Date(2027, 2, 1, 9, 0, 0, 0, time.Local)))
	res, err = mntdelete.Delete(f.repo, filter, mntdelete.PolicyDraftAuto, nil, "사유")
	must(t, err)
	if res.Deleted != 0 || res.Skipped != 3 {
		t.Fatalf("지난달 %+v", res)
	}
}

func TestDelete_byProjectAndBatch(t *testing.T) {
	f := newFixture(t)
	importAB(t, f)
	_, err := service.AutoGenerateMaintenanceWithOrder(f.repo, f.next.PlanID, "", 2027, 1)
	must(t, err)
	batches := f.repo.ListImportBatches("O01")
	var batchB string
	var projectB string
	for _, b := range batches {
		if strings.Contains(b.DestName, "사업B") {
			batchB, projectB = b.ID, b.DestProjectID
		}
	}
	for _, flt := range []mntdelete.Filter{{ProjectID: projectB}, {BatchID: batchB}} {
		flt.PlanID, flt.Year = f.next.PlanID, 2027
		items, err := mntdelete.Preview(f.repo, flt, mntdelete.PolicyDefault)
		must(t, err)
		if len(items) != 1 || items[0].Visit.ProjectID != projectB {
			t.Fatalf("%+v → %+v", flt, items)
		}
	}
}
