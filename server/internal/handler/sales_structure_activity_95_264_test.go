package handler

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
)

// 95-264 2단계: 활동 ↔ 하부 업무 연결, 활동 카드 칩, 지연 D+n, 대시보드 「수행 지연」.

func actForm264(date, pkg string) url.Values {
	v := url.Values{"activity_date": {date}, "activity_type": {"other"}, "activity_method": {"call"}, "title": {"수행 연결 활동"}}
	if pkg != "" {
		v.Set("package_id", pkg)
	}
	return v
}

// planWithPackage264 영업 건 + 단계 1개 + 하부 업무 1개(활동·직접완료).
func planWithPackage264(t *testing.T) (*echo.Echo, *sql.DB, string, string) {
	t.Helper()
	e, db, id := newPlanSales264(t)
	planPost(t, e, "/sales/"+id+"/phases", url.Values{"name": {"제안"}}, nil)
	ph := planPhaseID(t, db, "제안")
	planPost(t, e, "/sales/"+id+"/packages", url.Values{"phase_id": {ph}, "name": {"견적 제출"}, "due_date": {"2099-01-01"}}, nil)
	return e, db, id, planPkgID(t, db, "견적 제출")
}

func TestActivityLinksPackageAndProgress264(t *testing.T) {
	e, db, id, k := planWithPackage264(t)
	// 활동 폼에 하부 업무 선택이 있다(단계 › 하부 업무 형식)
	body := doGet(t, e, "/sales/"+id).Body.String()
	if !strings.Contains(body, "data-activity-package") || !strings.Contains(body, "제안 › 견적 제출") {
		t.Fatal("활동 폼에 수행 구조 하부 업무 선택이 없다")
	}
	// 예정(미래) 활동은 진행으로 안 센다
	if rec := doForm(t, e, "/sales/"+id+"/activities", actForm264("2099-06-01", k)); rec.Code != http.StatusSeeOther {
		t.Fatalf("활동 저장 %d", rec.Code)
	}
	if oneVal(t, db, `SELECT package_id FROM sales_activities WHERE sales_id=?`, id) != k {
		t.Fatal("package_id 가 저장되지 않았다")
	}
	body = doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	if !strings.Contains(body, `data-pkg-state="wait"`) {
		t.Fatal("예정 활동만 있는데 진행으로 잡혔다")
	}
	// 실적 활동이 생기면 진행 50%
	doForm(t, e, "/sales/"+id+"/activities", actForm264("2020-01-02", k))
	body = doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	if !strings.Contains(body, `data-pkg-state="run"`) || !strings.Contains(body, `>50%</span>`) || !strings.Contains(body, "수행 진행 50%") {
		t.Fatal("실적 활동 1건 후 진행 50%가 아니다")
	}
	// 연결된 활동 펼침·칩
	if !strings.Contains(body, "data-pkg-acts") || !strings.Contains(body, "연결된 활동 2건") {
		t.Fatal("하부 업무 행의 연결 활동 펼침이 없다")
	}
	tl := doGet(t, e, "/sales/"+id+"?tab=timeline").Body.String()
	if !strings.Contains(tl, "data-activity-package-chip") || !strings.Contains(tl, "수행: 제안 › 견적 제출") {
		t.Fatal("활동 카드에 「수행: 단계 › 하부 업무」 칩이 없다")
	}
	// 활동 삭제 시 되돌림
	aid := oneVal(t, db, `SELECT activity_id FROM sales_activities WHERE sales_id=? AND activity_date='2020-01-02'`, id)
	doForm(t, e, "/sales/activities/"+aid+"/delete", url.Values{})
	body = doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	if !strings.Contains(body, `data-pkg-state="wait"`) {
		t.Fatal("활동 삭제 후 진행률이 되돌아가지 않았다")
	}
}

func TestActivityPackageRejectsOtherSales264(t *testing.T) {
	e, db, id, _ := planWithPackage264(t)
	rec2 := doForm(t, e, "/sales", url.Values{"name": {"다른 영업"}})
	other := salesIDFromRedirect(t, rec2.Header().Get("Location"))
	planPost(t, e, "/sales/"+other+"/phases", url.Values{"name": {"남의 단계"}}, nil)
	planPost(t, e, "/sales/"+other+"/packages", url.Values{"phase_id": {planPhaseID(t, db, "남의 단계")}, "name": {"남의 업무"}}, nil)
	ok := planPkgID(t, db, "남의 업무")
	rec := doFormJSON(t, e, "/sales/"+id+"/activities", actForm264("2020-01-02", ok))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("다른 영업 건의 package_id: %d (400 기대)", rec.Code)
	}
	if oneVal(t, db, `SELECT COUNT(*) FROM sales_activities WHERE sales_id=?`, id) != "0" {
		t.Fatal("거부했는데 활동이 저장됐다")
	}
	// 존재하지 않는 ID 도 400
	if rec := doFormJSON(t, e, "/sales/"+id+"/activities", actForm264("2020-01-02", "SPK-none")); rec.Code != http.StatusBadRequest {
		t.Fatalf("없는 package_id: %d", rec.Code)
	}
}

func TestActivityPackageUpdateKeepsAndUnlinks264(t *testing.T) {
	e, db, id, k := planWithPackage264(t)
	doForm(t, e, "/sales/"+id+"/activities", actForm264("2020-01-02", k))
	aid := oneVal(t, db, `SELECT activity_id FROM sales_activities WHERE sales_id=?`, id)
	// 하부 업무를 완료 처리해 선택지에서 빠져도, 수정 폼이 기존 연결을 유지할 수 있어야 한다(서버는 같은 영업 건이면 허용)
	planPost(t, e, "/sales/"+id+"/packages/"+k+"/done", url.Values{"on": {"1"}}, nil)
	f := actForm264("2020-01-02", k)
	f.Set("title", "수정됨")
	if rec := doForm(t, e, "/sales/activities/"+aid, f); rec.Code != http.StatusSeeOther {
		t.Fatalf("수정 %d", rec.Code)
	}
	if oneVal(t, db, `SELECT package_id FROM sales_activities WHERE activity_id=?`, aid) != k {
		t.Fatal("수정 후 연결이 끊어졌다")
	}
	// 연결 해제
	f.Set("package_id", "")
	doForm(t, e, "/sales/activities/"+aid, f)
	if oneVal(t, db, `SELECT COALESCE(package_id,'') FROM sales_activities WHERE activity_id=?`, aid) != "" {
		t.Fatal("연결 해제가 안 된다")
	}
	// 연결이 풀리면 삭제가 다시 가능
	doForm(t, e, "/sales/"+id+"/activities", actForm264("2020-01-03", k))
	if rec := planPost(t, e, "/sales/"+id+"/packages/"+k+"/delete", url.Values{}, nil); !strings.Contains(rec.Header().Get("Location"), "plan_warn") {
		t.Fatal("연결 활동이 있는데 삭제가 허용됐다")
	}
}

func TestActivityPackageHiddenWhenNoStructure264(t *testing.T) {
	e, _, id := newPlanSales264(t)
	if body := doGet(t, e, "/sales/"+id).Body.String(); strings.Contains(body, "data-activity-package") {
		t.Fatal("하부 업무가 없는데 선택란이 보인다")
	}
}

func TestActivitySiteModeAutoPlan264(t *testing.T) {
	e, db, id := newPlanSales264(t)
	mkSite236(t, db, "CS-A", "가나초등학교")
	mkSite236(t, db, "CS-B", "다라초등학교")
	doForm(t, e, "/sales/"+id+"/sites", url.Values{"sales_site_id": {"CS-A", "CS-B"}})
	planPost(t, e, "/sales/"+id+"/phases", url.Values{"name": {"시연"}}, nil)
	ph := planPhaseID(t, db, "시연")
	planPost(t, e, "/sales/"+id+"/packages", url.Values{"phase_id": {ph}, "name": {"방문 시연"}, "track_mode": {"site"}}, nil)
	k := planPkgID(t, db, "방문 시연")
	// 작업 계획(3단계 화면 전이라 SQL 로 준비)
	if _, err := db.Exec(`INSERT INTO sales_plans(plan_id, package_id, sales_id, name) VALUES('SPL-1',?,?, '1차')`, k, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sales_plan_sites(plan_id, customer_id) VALUES('SPL-1','CS-A')`); err != nil {
		t.Fatal(err)
	}
	f := actForm264("2020-01-02", k)
	f.Set("activity_method", "visit")
	f.Set("site_customer_id", "CS-A")
	if rec := doForm(t, e, "/sales/"+id+"/activities", f); rec.Code != http.StatusSeeOther {
		t.Fatalf("방문 활동 %d", rec.Code)
	}
	if got := oneVal(t, db, `SELECT COALESCE(plan_id,'') FROM sales_activities WHERE sales_id=?`, id); got != "SPL-1" {
		t.Fatalf("사이트가 속한 작업 계획이 자동 연결되지 않았다: %q", got)
	}
	// 계획에 속하지 않은 사이트는 plan_id 비움
	g := actForm264("2020-01-03", k)
	g.Set("activity_method", "visit")
	g.Set("site_customer_id", "CS-B")
	doForm(t, e, "/sales/"+id+"/activities", g)
	if got := oneVal(t, db, `SELECT COALESCE(plan_id,'') FROM sales_activities WHERE site_customer_id='CS-B'`); got != "" {
		t.Fatalf("계획 밖 사이트에 plan_id %q", got)
	}
}

func TestPlanLateBadgeDPlusAndDashboardCard264(t *testing.T) {
	e, db, id := newPlanSales264(t)
	// 내 담당(admin-id) 영업 건으로 만든다
	if _, err := db.Exec(`UPDATE sales_projects SET sales_owner_id='admin-id' WHERE sales_id=?`, id); err != nil {
		t.Fatal(err)
	}
	planPost(t, e, "/sales/"+id+"/phases", url.Values{"name": {"제안"}}, nil)
	ph := planPhaseID(t, db, "제안")
	for _, n := range []string{"견적 제출", "제안서 작성"} {
		planPost(t, e, "/sales/"+id+"/packages", url.Values{"phase_id": {ph}, "name": {n}, "due_date": {"2020-01-01"}}, nil)
	}
	planPost(t, e, "/sales/"+id+"/packages", url.Values{"phase_id": {ph}, "name": {"미래 업무"}, "due_date": {"2099-01-01"}}, nil)
	body := doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	if !strings.Contains(body, "지연 D+") || !strings.Contains(body, "지연 2건") {
		t.Fatal("지연 배지(D+n)나 요약 지연 건수가 없다")
	}
	dash := doGet(t, e, "/sales/dashboard").Body.String()
	if !strings.Contains(dash, "data-plan-overdue") || !strings.Contains(dash, "수행 지연") || !strings.Contains(dash, "견적 제출") || strings.Contains(dash, "미래 업무") {
		t.Fatal("대시보드 수행 지연 카드가 맞지 않다")
	}
	// 보류하면 카드에서 빠진다
	k := planPkgID(t, db, "견적 제출")
	planPost(t, e, "/sales/"+id+"/packages/"+k+"/hold", url.Values{"on": {"1"}}, nil)
	if dash = doGet(t, e, "/sales/dashboard").Body.String(); strings.Contains(dash, "견적 제출") {
		t.Fatal("보류인데 수행 지연 카드에 남아 있다")
	}
	// 남의 담당 건은 안 보인다(공동 담당 표도 비운다)
	if _, err := db.Exec(`UPDATE sales_projects SET sales_owner_id='someone-else' WHERE sales_id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM sales_project_owners WHERE sales_id=?`, id); err != nil {
		t.Fatal(err)
	}
	if dash = doGet(t, e, "/sales/dashboard").Body.String(); strings.Contains(dash, "data-plan-overdue") {
		t.Fatal("다른 사람 담당 영업 건이 내 수행 지연에 보인다")
	}
	// 종료된 영업 건은 집계에서 제외
	if _, err := db.Exec(`UPDATE sales_projects SET sales_owner_id='admin-id', stage='closed' WHERE sales_id=?`, id); err != nil {
		t.Fatal(err)
	}
	if dash = doGet(t, e, "/sales/dashboard").Body.String(); strings.Contains(dash, "data-plan-overdue") {
		t.Fatal("종료된 영업 건이 수행 지연에 집계된다")
	}
}

func TestPlanDashboardTopTen264(t *testing.T) {
	e, db, id := newPlanSales264(t)
	db.Exec(`UPDATE sales_projects SET sales_owner_id='admin-id' WHERE sales_id=?`, id)
	planPost(t, e, "/sales/"+id+"/phases", url.Values{"name": {"많은 업무"}}, nil)
	ph := planPhaseID(t, db, "많은 업무")
	for i := 0; i < 13; i++ {
		planPost(t, e, "/sales/"+id+"/packages", url.Values{"phase_id": {ph}, "name": {"지연업무" + string(rune('A'+i))}, "due_date": {"2020-01-01"}}, nil)
	}
	dash := doGet(t, e, "/sales/dashboard").Body.String()
	if strings.Count(dash, "지연업무") != 10 || !strings.Contains(dash, "13건") || !strings.Contains(dash, "상위 10건만") {
		t.Fatalf("상위 10건 제한: %d줄", strings.Count(dash, "지연업무"))
	}
}

func TestTimelinePackageFilter264(t *testing.T) {
	e, _, id, k := planWithPackage264(t)
	doForm(t, e, "/sales/"+id+"/activities", actForm264("2020-01-02", k))
	f := actForm264("2020-01-03", "")
	f.Set("title", "연결 없는 활동")
	doForm(t, e, "/sales/"+id+"/activities", f)
	all := doGet(t, e, "/sales/"+id+"?tab=timeline").Body.String()
	if !strings.Contains(all, "연결 없는 활동") || strings.Contains(all, "data-pkg-filter") {
		t.Fatal("전체 보기가 맞지 않다")
	}
	only := doGet(t, e, "/sales/"+id+"?tab=timeline&pkg="+k).Body.String()
	if strings.Contains(only, "연결 없는 활동") || !strings.Contains(only, "수행 연결 활동") || !strings.Contains(only, "data-pkg-filter") {
		t.Fatal("하부 업무 필터가 맞지 않다")
	}
}

func TestSalesPlanActivityBrowser264(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	e, db, id, k := planWithPackage264(t)
	// 기한이 지난 하부 업무 + 내 담당 영업 건(대시보드 카드)
	if _, err := db.Exec(`UPDATE sales_packages SET due_date='2020-01-01' WHERE package_id=?`, k); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE sales_projects SET sales_owner_id='admin-id' WHERE sales_id=?`, id); err != nil {
		t.Fatal(err)
	}
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-264"))
	_ = os.MkdirAll(shot, 0o755)
	cmd := exec.Command("node", "95_264_sales_plan_activity_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"ADMIN_COOKIE="+jwtCookie(t).Value, "SCREENSHOT_DIR="+shot, "SALES_ID="+id, "PKG_ID="+k)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}
