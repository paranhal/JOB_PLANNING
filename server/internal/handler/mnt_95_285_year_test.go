package handler

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

func new285App(t *testing.T) (*echo.Echo, *sql.DB, *repository.MaintenanceRepo, *model.MaintenancePlan) {
	t.Helper()
	e, db, mnt, p := newMnt95107App(t)
	h := New(db)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.POST("/maintenance/:id/visits", h.Maintenance.AddVisit, h.Auth.RequireMaintenanceEdit)
	g.POST("/maintenance/:id/assign", h.Maintenance.AssignUnassignedSlot, h.Auth.RequireMaintenanceEdit)
	g.POST("/maintenance/:id/bulk", h.Maintenance.AssignUnassignedSlotsBulk, h.Auth.RequireMaintenanceEdit)
	g.GET("/maintenance/:id/manage", h.Maintenance.ManagePlan)
	g.POST("/maintenance/:id/year-mismatch/move", h.Maintenance.MoveYearMismatch, h.Auth.RequireMaintenanceEdit)
	g.GET("/maintenance/new", h.Maintenance.NewPlanPage)
	return e, db, mnt, p
}

func row285(t *testing.T, db *sql.DB, id string) (plan, date string) {
	t.Helper()
	if err := db.QueryRow(`SELECT plan_id, visit_date FROM maintenance_visits WHERE visit_id=?`, id).Scan(&plan, &date); err != nil {
		t.Fatal(err)
	}
	return
}

func plan285(t *testing.T, mnt *repository.MaintenanceRepo, org string, year int) *model.MaintenancePlan {
	t.Helper()
	p, err := mnt.CreatePlanForOrg(org, year, "p")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func visit285(t *testing.T, mnt *repository.MaintenanceRepo, planID, date, cust string) string {
	t.Helper()
	return insert105Visit(t, mnt, model.MaintenanceVisit{PlanID: planID, VisitDate: date, CustomerID: cust, ProductType: "KLAS", Assignee: "최혜영", Notes: "유지"})
}

func count285(t *testing.T, db *sql.DB, q string, args ...any) (n int) {
	t.Helper()
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return
}

func Test95_285_ResolvePlanForDate(t *testing.T) {
	_, _, mnt, p26 := new285App(t)
	if id, err := mnt.PlanIDForVisitDate(p26.PlanID, "2026-12-31"); err != nil || id != p26.PlanID {
		t.Fatalf("같은 연도 %s %v", id, err)
	}
	var missing repository.PlanMissingError
	if _, err := mnt.PlanIDForVisitDate(p26.PlanID, "2027-01-01"); !errors.As(err, &missing) || missing.Year != 2027 {
		t.Fatalf("계획 없음 %v", err)
	}
	// 다른 조직의 2027 계획은 쓰지 않는다.
	plan285(t, mnt, "O03", 2027)
	if _, err := mnt.PlanIDForVisitDate(p26.PlanID, "2027-01-01"); !errors.As(err, &missing) {
		t.Fatalf("조직 분리 %v", err)
	}
	p27 := plan285(t, mnt, model.OrgIDLibrary, 2027)
	if id, err := mnt.PlanIDForVisitDate(p26.PlanID, "2027-01-01"); err != nil || id != p27.PlanID {
		t.Fatalf("다음 해 %s %v", id, err)
	}
	if got, err := mnt.ResolvePlanForDate(model.OrgIDLibrary, "2027-01-05"); err != nil || got.PlanID != p27.PlanID {
		t.Fatalf("resolve %v", err)
	}
}

func Test95_285_RepositoryGuard(t *testing.T) {
	_, db, mnt, p26 := new285App(t)
	if _, err := mnt.InsertVisitFullID(model.MaintenanceVisit{PlanID: p26.PlanID, VisitDate: "2027-01-04", CustomerID: "c107a", ProductType: "KLAS"}); err == nil {
		t.Fatal("계획 없는 연도 insert 가 저장됨")
	}
	id := visit285(t, mnt, p26.PlanID, "2026-12-31", "c107a")
	v, _ := mnt.GetVisit(id)
	v.VisitDate = "2027-01-01"
	if err := mnt.UpdateVisit(*v); err == nil {
		t.Fatal("계획 없는 연도 update 가 저장됨")
	}
	if err := mnt.SetVisitDate(id, "2027-01-01"); err == nil {
		t.Fatal("계획 없는 연도 SetVisitDate")
	}
	if _, d := row285(t, db, id); d != "2026-12-31" {
		t.Fatalf("변경됨 %s", d)
	}
	p27 := plan285(t, mnt, model.OrgIDLibrary, 2027)
	if err := mnt.SetVisitDate(id, "2027-01-01"); err != nil {
		t.Fatal(err)
	}
	if plan, _ := row285(t, db, id); plan != p27.PlanID {
		t.Fatal("SetVisitDate 계획 연결")
	}
	v, _ = mnt.GetVisit(id)
	v.VisitDate = "2026-12-31"
	if err := mnt.UpdateVisit(*v); !errors.Is(err, repository.ErrPlanYearMismatch) {
		t.Fatalf("해석 없이 직접 저장 %v", err)
	}
	if _, err := mnt.InsertVisitFullID(model.MaintenanceVisit{PlanID: p26.PlanID, VisitDate: "2027-03-02", CustomerID: "c107a", ProductType: "KLAS"}); !errors.Is(err, repository.ErrPlanYearMismatch) {
		t.Fatalf("직접 insert %v", err)
	}
	v.PlanID = p26.PlanID
	if err := mnt.UpdateVisit(*v); err != nil {
		t.Fatal(err)
	}
	if plan, _ := row285(t, db, id); plan != p26.PlanID {
		t.Fatal("UpdateVisit 되돌림")
	}
	// 날짜를 그대로 두는 저장은 기존(불일치) 계획을 지킨다.
	db.Exec(`UPDATE maintenance_visits SET visit_date='2027-01-08' WHERE visit_id=?`, id)
	v, _ = mnt.GetVisit(id)
	v.Notes = "메모"
	if err := mnt.UpdateVisit(*v); err != nil {
		t.Fatal(err)
	}
	if plan, _ := row285(t, db, id); plan != p26.PlanID {
		t.Fatal("날짜 안 바꾼 저장이 계획을 옮김")
	}
	// 완료 방문은 다른 연도로 못 옮긴다.
	done := insert105Visit(t, mnt, model.MaintenanceVisit{PlanID: p26.PlanID, VisitDate: "2026-12-01", CustomerID: "c107c", ProductType: "KLAS", Completed: true, CompletedDate: "2026-12-01"})
	v, _ = mnt.GetVisit(done)
	v.VisitDate = "2027-01-05"
	v.PlanID = p27.PlanID
	if err := mnt.UpdateVisit(*v); !errors.Is(err, repository.ErrCompletedYearMove) {
		t.Fatalf("완료 %v", err)
	}
}

func Test95_285_MoveVisit(t *testing.T) {
	e, db, mnt, p26 := new285App(t)
	id := visit285(t, mnt, p26.PlanID, "2026-12-15", "c107a")
	rec := postMove105(t, e, id, "2027-01-05", jwtCookie(t))
	j := parseMove105(t, rec)
	if rec.Code != http.StatusConflict || j["code"] != "plan_missing" || j["can_create"] != true {
		t.Fatalf("%d %v", rec.Code, j)
	}
	if _, d := row285(t, db, id); d != "2026-12-15" {
		t.Fatal("확인 전에 저장됨")
	}
	if n := count285(t, db, `SELECT COUNT(*) FROM maintenance_plans WHERE plan_year=2027`); n != 0 {
		t.Fatal("자동 생성")
	}
	rec = doFormWith(t, e, "/maintenance/visits/"+id+"/move", url.Values{"date": {"2027-01-05"}, "create_plan": {"1"}}, jwtCookie(t))
	j = parseMove105(t, rec)
	if rec.Code != 200 || j["plan_changed"] != true || strings.Contains(rec.Body.String(), "계획 연도 밖") {
		t.Fatalf("%d %v", rec.Code, j)
	}
	plan, d := row285(t, db, id)
	p27, err := mnt.ResolvePlanForDate(model.OrgIDLibrary, d)
	if err != nil || plan != p27.PlanID || d != "2027-01-05" {
		t.Fatalf("저장 %s %s %v", plan, d, err)
	}
}

func Test95_285_AddUpdateAssignBulk(t *testing.T) {
	e, db, mnt, p26 := new285App(t)
	db.Exec(`INSERT INTO maintenance_site_config(customer_id,short_name,org_id,inspection_cycle) VALUES('c107a','해미',?, 'monthly'),('c107c','종촌',?,'monthly')`, model.OrgIDLibrary, model.OrgIDLibrary)
	add := url.Values{"visit_date": {"2027-01-05"}, "customer_id": {"c107a"}, "product_type": {"KLAS"}, "assignee": {"최혜영"}}
	doFormWith(t, e, "/maintenance/"+p26.PlanID+"/visits", add, jwtCookie(t))
	if n := count285(t, db, `SELECT COUNT(*) FROM maintenance_visits`); n != 0 {
		t.Fatal("계획 없이 저장됨")
	}
	p27 := plan285(t, mnt, model.OrgIDLibrary, 2027)
	rec := doFormWith(t, e, "/maintenance/"+p26.PlanID+"/visits", add, jwtCookie(t))
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, p27.PlanID) || !strings.Contains(loc, "month=1") {
		t.Fatalf("add redirect %d %s %s", rec.Code, loc, rec.Body.String())
	}
	if n := count285(t, db, `SELECT COUNT(*) FROM maintenance_visits WHERE plan_id=? AND visit_date='2027-01-05'`, p27.PlanID); n != 1 {
		t.Fatal("add plan")
	}

	id := visit285(t, mnt, p26.PlanID, "2026-12-31", "c107c")
	rec = doFormWith(t, e, "/maintenance/visits/"+id+"/update", url.Values{"visit_date": {"2027-01-11"}, "customer_id": {"c107c"}, "product_type": {"KLAS"}, "assignee": {"최혜영"}, "plan_id": {p26.PlanID}}, jwtCookie(t))
	if plan, d := row285(t, db, id); plan != p27.PlanID || d != "2027-01-11" {
		t.Fatalf("update %d %s %s %s", rec.Code, plan, d, rec.Body.String())
	}

	rec = doFormWith(t, e, "/maintenance/"+p26.PlanID+"/assign", url.Values{"visit_date": {"2027-01-18"}, "customer_id": {"c107a"}, "product_type": {"KLAS"}, "assignee": {"최혜영"}, "dup_reason": {"x"}, "confirm_dup": {"1"}}, jwtCookie(t))
	if n := count285(t, db, `SELECT COUNT(*) FROM maintenance_visits WHERE plan_id=? AND visit_date='2027-01-18'`, p27.PlanID); n != 1 {
		t.Fatalf("assign %d %s", rec.Code, rec.Body.String())
	}

	if _, err := mnt.AssignSlotID(model.MaintenanceVisit{PlanID: p26.PlanID, VisitDate: "2027-02-01", CustomerID: "c107c", ProductType: "KLAS"}); err != nil {
		t.Fatal(err)
	}
	if n := count285(t, db, `SELECT COUNT(*) FROM maintenance_visits WHERE plan_id=? AND visit_date='2027-02-01'`, p27.PlanID); n != 1 {
		t.Fatal("AssignSlotID")
	}
}

func Test95_285_CalendarAdjacentYear(t *testing.T) {
	e, _, mnt, p26 := new285App(t)
	visit285(t, mnt, p26.PlanID, "2026-12-15", "c107c")
	get := func(planID, month string) string {
		return doGetWith(t, e, "/maintenance/"+planID+"?view=calendar&month="+month+"&all=1", jwtCookie(t)).Body.String()
	}
	body := get(p26.PlanID, "12")
	if !strings.Contains(body, "/maintenance/new?year=2027") || !strings.Contains(body, "2027년 계획 만들기") {
		t.Fatal("계획 없을 때 만들기 링크")
	}
	p27 := plan285(t, mnt, model.OrgIDLibrary, 2027)
	id := visit285(t, mnt, p27.PlanID, "2027-01-04", "c107a")
	body = get(p26.PlanID, "12")
	if !strings.Contains(body, `class="mnt-cal-chip-other"`) || !strings.Contains(body, "읽기 전용") || strings.Contains(body, `data-visit-id="`+id+`"`) {
		t.Fatal("다음 해 칸 읽기 전용 칩")
	}
	if !strings.Contains(body, "/maintenance/"+p27.PlanID+"?view=calendar&amp;month=1") && !strings.Contains(body, "/maintenance/"+p27.PlanID+"?view=calendar&month=1") {
		t.Fatal("› 링크")
	}
	body = get(p27.PlanID, "1")
	if !strings.Contains(body, p26.PlanID+"?view=calendar") || !strings.Contains(body, "month=12") {
		t.Fatal("‹ 링크")
	}
}

func Test95_285_YearMismatch(t *testing.T) {
	e, db, mnt, p26 := new285App(t)
	a := visit285(t, mnt, p26.PlanID, "2026-12-15", "c107a")
	b := visit285(t, mnt, p26.PlanID, "2026-12-16", "c107c")
	db.Exec(`UPDATE maintenance_visits SET visit_date='2027-01-05' WHERE visit_id=?`, a)
	db.Exec(`UPDATE maintenance_visits SET visit_date='2027-01-06', completed=1 WHERE visit_id=?`, b)
	other := plan285(t, mnt, "O03", 2026)
	o := visit285(t, mnt, other.PlanID, "2026-12-15", "c107b")
	db.Exec(`UPDATE maintenance_visits SET visit_date='2027-01-05' WHERE visit_id=?`, o)
	body := doGetWith(t, e, "/maintenance/"+p26.PlanID+"/manage", jwtCookie(t)).Body.String()
	if !strings.Contains(body, "연도 불일치 방문 2건") || !strings.Contains(body, "2027년 계획 없음") {
		t.Fatal("목록")
	}
	p27 := plan285(t, mnt, model.OrgIDLibrary, 2027)
	plan285(t, mnt, "O03", 2027)
	doFormWith(t, e, "/maintenance/"+p26.PlanID+"/year-mismatch/move", url.Values{"visit_id": {a, b, o}}, jwtCookie(t))
	if plan, d := row285(t, db, a); plan != p27.PlanID || d != "2027-01-05" {
		t.Fatal("이동")
	}
	if plan, _ := row285(t, db, b); plan != p26.PlanID {
		t.Fatal("완료 방문은 그대로")
	}
	if plan, _ := row285(t, db, o); plan != other.PlanID {
		t.Fatal("다른 조직 방문을 옮김")
	}
	// 조회 권한만 있는 사용자는 옮길 수 없다.
	users := repository.NewUserRepo(db)
	u := &model.User{Username: "ro285", PasswordHash: HashPassword("password10"), FullName: "조회", Role: model.RoleCLevel, IsActive: true, OrgID: model.OrgIDLibrary, ProfileDone: true}
	if err := users.Create(u); err != nil {
		t.Fatal(err)
	}
	got, _ := users.GetByUsername("ro285")
	db.Exec(`UPDATE maintenance_visits SET plan_id=? WHERE visit_id=?`, p26.PlanID, a)
	rec := doFormWith(t, e, "/maintenance/"+p26.PlanID+"/year-mismatch/move", url.Values{"visit_id": {a}}, jwtCookieUser(t, got))
	if plan, _ := row285(t, db, a); plan != p26.PlanID {
		t.Fatalf("권한 없이 이동 %d", rec.Code)
	}
}

func Test95_285_NewPlanChecklist(t *testing.T) {
	e, _, _, _ := new285App(t)
	body := doGetWith(t, e, "/maintenance/new?year=2027", jwtCookie(t)).Body.String()
	if !strings.Contains(body, `value="2027"`) || !strings.Contains(body, "2027년 휴무일") || !strings.Contains(body, "점검 사이트 설정") {
		t.Fatal("체크 안내")
	}
}

func Test95_285_Browser(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	e, db, mnt, p26 := new285App(t)
	id := visit285(t, mnt, p26.PlanID, "2026-12-15", "c107c")
	static, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	e.Static("/static", static)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	cmd := exec.Command("node", "95_285_mnt_year_browser.mjs")
	cmd.Dir = filepath.Join(static, "js")
	cmd.Env = append(os.Environ(), "BASE_URL="+srv.URL, "AUTH_COOKIE="+jwtCookie(t).Value, "PLAN_ID="+p26.PlanID, "VISIT_ID="+id)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if s := string(out); strings.Contains(s, "Executable doesn't exist") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, out)
	}
	t.Log(string(out))
	if n := count285(t, db, `SELECT COUNT(*) FROM maintenance_visits v JOIN maintenance_plans p USING(plan_id) WHERE v.visit_date='2027-01-05' AND p.plan_year=2027`); n != 1 {
		t.Fatalf("방문 추가 2027-01-05 저장 %d\n%s", n, out)
	}
}

func Test95_285_BulkAssign(t *testing.T) {
	e, db, mnt, p26 := new285App(t)
	db.Exec(`INSERT INTO maintenance_site_config(customer_id,short_name,org_id,inspection_cycle) VALUES('c107a','해미',?, 'monthly')`, model.OrgIDLibrary)
	cfgs, _ := mnt.ListSiteConfigs()
	slots, err := mnt.ListOpenUnassignedSlotsFrom(p26.PlanID, 2026, 12, cfgs, nil)
	if err != nil || len(slots) == 0 {
		t.Fatalf("slots %d %v", len(slots), err)
	}
	form := url.Values{"slot_key": {slotKeyOf(slots[0])}, "month": {"12"}, "visit_date": {"2027-01-04"}, "assignee": {"최혜영"}}
	rec := doFormWith(t, e, "/maintenance/"+p26.PlanID+"/bulk", form, jwtCookie(t))
	if n := count285(t, db, `SELECT COUNT(*) FROM maintenance_visits`); n != 0 {
		t.Fatalf("계획 없이 일괄 배정 %d %s", rec.Code, rec.Body.String())
	}
	p27 := plan285(t, mnt, model.OrgIDLibrary, 2027)
	rec = doFormWith(t, e, "/maintenance/"+p26.PlanID+"/bulk", form, jwtCookie(t))
	if n := count285(t, db, `SELECT COUNT(*) FROM maintenance_visits WHERE plan_id=? AND visit_date='2027-01-04'`, p27.PlanID); n != 1 {
		t.Fatalf("일괄 배정 %d %s %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
}

func Test95_285_YearBoundaryMove(t *testing.T) {
	e, db, mnt, p26 := new285App(t)
	p27 := plan285(t, mnt, model.OrgIDLibrary, 2027)
	id := visit285(t, mnt, p26.PlanID, "2026-12-31", "c107a")
	for _, step := range []struct{ date, plan string }{{"2027-01-01", p27.PlanID}, {"2026-12-31", p26.PlanID}} {
		rec := postMove105(t, e, id, step.date, jwtCookie(t))
		if rec.Code != 200 || parseMove105(t, rec)["plan_changed"] != true {
			t.Fatalf("%s %d %s", step.date, rec.Code, rec.Body.String())
		}
		if plan, d := row285(t, db, id); plan != step.plan || d != step.date {
			t.Fatalf("%s → %s %s", step.date, plan, d)
		}
	}
}

// 방문 조치 화면에서 방문일을 다음 해로 바꿔도 그 해 계획으로 연결한다.
func Test95_285_VisitActionDate(t *testing.T) {
	e, db, mnt, p26 := new285App(t)
	h := New(db)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.POST("/maintenance/visits/:visit_id/action", h.Maintenance.UpdateVisitAction, h.Auth.RequireMaintenanceEdit)
	id := visit285(t, mnt, p26.PlanID, "2026-12-15", "c107a")
	form := url.Values{"visit_date": {"2027-01-07"}, "assignee": {"최혜영"}}
	doFormWith(t, e, "/maintenance/visits/"+id+"/action", form, jwtCookie(t))
	if plan, d := row285(t, db, id); plan != p26.PlanID || d != "2026-12-15" {
		t.Fatalf("계획 없이 저장 %s %s", plan, d)
	}
	p27 := plan285(t, mnt, model.OrgIDLibrary, 2027)
	rec := doFormWith(t, e, "/maintenance/visits/"+id+"/action", form, jwtCookie(t))
	if plan, d := row285(t, db, id); plan != p27.PlanID || d != "2027-01-07" {
		t.Fatalf("조치 저장 %d %s %s %s", rec.Code, plan, d, rec.Body.String()[:200])
	}
}
