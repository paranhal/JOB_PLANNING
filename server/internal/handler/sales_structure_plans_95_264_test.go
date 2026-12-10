package handler

import (
	"database/sql"
	"fmt"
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

// 95-264 3단계: 작업 계획·대상 사이트·방문 자동 반영.

// sitePlan264 영업 건 + 사이트 n곳 등록 + 단계 + site 모드 하부 업무. 사이트는 CS-1.. 이름은 "시연학교N".
func sitePlan264(t *testing.T, n int) (*echo.Echo, *sql.DB, string, string, []string) {
	t.Helper()
	e, db, id := newPlanSales264(t)
	var ids []string
	for i := 1; i <= n; i++ {
		cid := fmt.Sprintf("CS-%d", i)
		mkSite236(t, db, cid, fmt.Sprintf("시연학교%d", i))
		ids = append(ids, cid)
	}
	if rec := doForm(t, e, "/sales/"+id+"/sites", url.Values{"sales_site_ids": {strings.Join(ids, ",")}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("사이트 등록 %d", rec.Code)
	}
	planPost(t, e, "/sales/"+id+"/phases", url.Values{"name": {"시연"}}, nil)
	planPost(t, e, "/sales/"+id+"/packages", url.Values{"phase_id": {planPhaseID(t, db, "시연")}, "name": {"방문 시연"}, "track_mode": {"site"}}, nil)
	return e, db, id, planPkgID(t, db, "방문 시연"), ids
}

func mkPlan264(t *testing.T, e *echo.Echo, id, k, name, due string, sites []string) {
	t.Helper()
	rec := planPost(t, e, "/sales/"+id+"/packages/"+k+"/plans", url.Values{"name": {name}, "due_date": {due}, "plan_site_ids": {strings.Join(sites, ",")}}, nil)
	if rec.Code != http.StatusSeeOther || strings.Contains(rec.Header().Get("Location"), "plan_warn") {
		t.Fatalf("계획 생성: %d %s", rec.Code, rec.Header().Get("Location"))
	}
}

func visit264(t *testing.T, e *echo.Echo, id, date, site, pkg string) {
	t.Helper()
	f := actForm264(date, pkg)
	f.Set("activity_method", "visit")
	f.Set("site_customer_id", site)
	if rec := doForm(t, e, "/sales/"+id+"/activities", f); rec.Code != http.StatusSeeOther {
		t.Fatalf("방문 활동 %d", rec.Code)
	}
}

func TestPlanSiteVisitAutoCountAndRevert264(t *testing.T) {
	e, db, id, k, _ := sitePlan264(t, 3)
	mkPlan264(t, e, id, k, "1차 방문", "2099-01-01", []string{"CS-1", "CS-2"})
	body := doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	if !strings.Contains(body, "data-plan-row") || !strings.Contains(body, "방문 0/2곳") || !strings.Contains(body, `data-pkg-state="wait"`) {
		t.Fatal("초기 계획 표시가 맞지 않다")
	}
	// 하부 업무 연결 없이(package_id 비움) 방문만 해도 계획에 속한 사이트면 자동 집계
	visit264(t, e, id, "2020-01-02", "CS-1", "")
	body = doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	if !strings.Contains(body, "방문 1/2곳") || !strings.Contains(body, `data-pkg-state="run"`) || !strings.Contains(body, `>50%</span>`) {
		t.Fatal("방문 1/2 → 진행 50% 로 안 잡힌다")
	}
	// 계획에 없는 사이트(CS-3) 방문은 분모·분자에 영향 없음
	visit264(t, e, id, "2020-01-03", "CS-3", "")
	if body = doGet(t, e, "/sales/"+id+"?tab=plan").Body.String(); !strings.Contains(body, "방문 1/2곳") {
		t.Fatal("계획 밖 사이트 방문이 집계에 섞였다")
	}
	// 미래(예정) 방문은 방문 완료가 아니다
	visit264(t, e, id, "2099-05-05", "CS-2", "")
	if body = doGet(t, e, "/sales/"+id+"?tab=plan").Body.String(); !strings.Contains(body, "방문 1/2곳") || strings.Contains(body, "data-pkg-complete-confirm") {
		t.Fatal("예정 방문이 방문 완료로 집계됐다")
	}
	// 실적 방문으로 전부 방문 → 완료 확인 버튼
	visit264(t, e, id, "2020-01-04", "CS-2", "")
	body = doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	if !strings.Contains(body, "방문 2/2곳") || !strings.Contains(body, "data-pkg-complete-confirm") || !strings.Contains(body, "모든 사이트를 방문했습니다") {
		t.Fatal("전부 방문했는데 완료 확인 버튼이 없다")
	}
	if strings.Contains(body, `data-pkg-state="done"`) {
		t.Fatal("전부 방문해도 자동 완료 처리되면 안 된다(확인 버튼)")
	}
	// 버튼을 누르면 완료
	planPost(t, e, "/sales/"+id+"/packages/"+k+"/done", url.Values{"on": {"1"}}, nil)
	if body = doGet(t, e, "/sales/"+id+"?tab=plan").Body.String(); !strings.Contains(body, `data-pkg-state="done"`) {
		t.Fatal("완료 처리가 안 된다")
	}
	planPost(t, e, "/sales/"+id+"/packages/"+k+"/done", url.Values{"on": {"0"}}, nil)
	// 활동 삭제 시 되돌림
	aid := oneVal(t, db, `SELECT activity_id FROM sales_activities WHERE site_customer_id='CS-2' AND activity_date='2020-01-04'`)
	doForm(t, e, "/sales/activities/"+aid+"/delete", url.Values{})
	body = doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	if !strings.Contains(body, "방문 1/2곳") || strings.Contains(body, "data-pkg-complete-confirm") {
		t.Fatal("활동 삭제 후 되돌아가지 않았다")
	}
}

func TestPlanExcludedAndRemovedSites264(t *testing.T) {
	e, db, id, k, _ := sitePlan264(t, 3)
	mkPlan264(t, e, id, k, "계획", "", []string{"CS-1", "CS-2", "CS-3"})
	visit264(t, e, id, "2020-01-02", "CS-1", "")
	// 제외하면 분모에서 빠진다
	doForm(t, e, "/sales/"+id+"/sites/CS-3/exclude", url.Values{"reason": {"폐교"}})
	body := doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	if !strings.Contains(body, "방문 1/2곳") || !strings.Contains(body, "(제외)") {
		t.Fatal("제외 사이트가 분모에서 안 빠졌다")
	}
	// 제외 해제하면 되돌아온다
	doForm(t, e, "/sales/"+id+"/sites/CS-3/restore", url.Values{})
	if body = doGet(t, e, "/sales/"+id+"?tab=plan").Body.String(); !strings.Contains(body, "방문 1/3곳") {
		t.Fatal("제외 해제 후 분모가 복구되지 않았다")
	}
	// 대상 사이트에서 빼면 계획의 연결도 정리
	doForm(t, e, "/sales/"+id+"/sites/CS-2/remove", url.Values{})
	if oneVal(t, db, `SELECT COUNT(*) FROM sales_plan_sites WHERE customer_id='CS-2'`) != "0" {
		t.Fatal("사이트를 뺐는데 작업 계획 연결이 남았다")
	}
	if body = doGet(t, e, "/sales/"+id+"?tab=plan").Body.String(); !strings.Contains(body, "방문 1/2곳") {
		t.Fatal("사이트를 뺀 뒤 분모가 안 맞다")
	}
}

func TestPlanRejectsUnregisteredAndWrongMode264(t *testing.T) {
	e, db, id, k, _ := sitePlan264(t, 2)
	mkSite236(t, db, "CS-X", "미등록학교")
	rec := planPost(t, e, "/sales/"+id+"/packages/"+k+"/plans", url.Values{"name": {"x"}, "plan_site_ids": {"CS-1,CS-X"}}, nil)
	if !strings.Contains(rec.Header().Get("Location"), "plan_warn") || oneVal(t, db, `SELECT COUNT(*) FROM sales_plans`) != "0" {
		t.Fatal("영업 건에 등록되지 않은 사이트가 허용됐다")
	}
	planPost(t, e, "/sales/"+id+"/packages", url.Values{"phase_id": {planPhaseID(t, db, "시연")}, "name": {"일반 업무"}}, nil)
	g := planPkgID(t, db, "일반 업무")
	rec = planPost(t, e, "/sales/"+id+"/packages/"+g+"/plans", url.Values{"name": {"y"}}, nil)
	if !strings.Contains(rec.Header().Get("Location"), "plan_warn") {
		t.Fatal("task 모드 하부 업무에 작업 계획이 만들어졌다")
	}
	// 다른 영업 건의 하부 업무에는 못 만든다
	rec2 := doForm(t, e, "/sales", url.Values{"name": {"다른 영업"}})
	other := salesIDFromRedirect(t, rec2.Header().Get("Location"))
	rec = planPost(t, e, "/sales/"+other+"/packages/"+k+"/plans", url.Values{"name": {"z"}}, nil)
	if !strings.Contains(rec.Header().Get("Location"), "plan_warn") || oneVal(t, db, `SELECT COUNT(*) FROM sales_plans`) != "0" {
		t.Fatal("다른 영업 건에 작업 계획이 만들어졌다")
	}
}

func TestPlanUpdateSitesDeleteKeepsVisits264(t *testing.T) {
	e, db, id, k, _ := sitePlan264(t, 3)
	mkPlan264(t, e, id, k, "계획", "", []string{"CS-1", "CS-2"})
	pl := oneVal(t, db, `SELECT plan_id FROM sales_plans`)
	visit264(t, e, id, "2020-01-02", "CS-1", k)
	if oneVal(t, db, `SELECT plan_id FROM sales_activities WHERE site_customer_id='CS-1'`) != pl {
		t.Fatal("plan_id 자동 연결 안 됨")
	}
	planPost(t, e, "/sales/"+id+"/plans/"+pl, url.Values{"name": {"이름 변경"}, "due_date": {"2099-02-02"}}, nil)
	if oneVal(t, db, `SELECT name||due_date FROM sales_plans`) != "이름 변경2099-02-02" {
		t.Fatal("수정 안 됨")
	}
	// 대상 사이트 교체: CS-1 을 빼면 활동의 plan_id 만 비우고 활동은 남는다
	planPost(t, e, "/sales/"+id+"/plans/"+pl+"/sites", url.Values{"plan_site_ids": {"CS-2,CS-3"}}, nil)
	if oneVal(t, db, `SELECT COUNT(*) FROM sales_plan_sites WHERE plan_id=?`, pl) != "2" {
		t.Fatal("사이트 교체 실패")
	}
	if oneVal(t, db, `SELECT COALESCE(plan_id,'') FROM sales_activities WHERE site_customer_id='CS-1'`) != "" {
		t.Fatal("계획에서 빠진 사이트 활동의 plan_id 가 남았다")
	}
	// 계획 삭제: 방문 활동은 남는다
	planPost(t, e, "/sales/"+id+"/plans/"+pl+"/delete", url.Values{}, nil)
	if oneVal(t, db, `SELECT COUNT(*) FROM sales_plans`) != "0" || oneVal(t, db, `SELECT COUNT(*) FROM sales_plan_sites`) != "0" {
		t.Fatal("계획 삭제 실패")
	}
	if oneVal(t, db, `SELECT COUNT(*) FROM sales_activities`) != "1" {
		t.Fatal("계획을 지웠더니 활동이 사라졌다")
	}
	// 활동이 연결된 하부 업무 삭제는 여전히 거부
	if rec := planPost(t, e, "/sales/"+id+"/packages/"+k+"/delete", url.Values{}, nil); !strings.Contains(rec.Header().Get("Location"), "plan_warn") {
		t.Fatal("연결 활동이 있는 하부 업무가 삭제됐다")
	}
}

func TestPlanSameSiteTwoPackagesIndependent264(t *testing.T) {
	e, db, id, k1, _ := sitePlan264(t, 2)
	planPost(t, e, "/sales/"+id+"/packages", url.Values{"phase_id": {planPhaseID(t, db, "시연")}, "name": {"2차 방문"}, "track_mode": {"site"}}, nil)
	k2 := planPkgID(t, db, "2차 방문")
	mkPlan264(t, e, id, k1, "A", "", []string{"CS-1", "CS-2"})
	mkPlan264(t, e, id, k2, "B", "", []string{"CS-1"})
	visit264(t, e, id, "2020-01-02", "CS-1", "")
	body := doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	if !strings.Contains(body, "방문 1/2곳") || !strings.Contains(body, "방문 1/1곳") {
		t.Fatal("같은 사이트가 두 하부 업무에서 독립 집계되지 않는다")
	}
}

func TestPlanLateAndCopyWithoutSites264(t *testing.T) {
	e, db, id, k, _ := sitePlan264(t, 2)
	mkPlan264(t, e, id, k, "지난 계획", "2020-01-01", []string{"CS-1", "CS-2"})
	body := doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	if !strings.Contains(body, " data-plan-late x-data") || !strings.Contains(body, "data-pkg-late") {
		t.Fatal("기한 지난 작업 계획이 지연이 아니다")
	}
	// 전부 방문하면 지연 해소
	visit264(t, e, id, "2020-01-02", "CS-1", "")
	visit264(t, e, id, "2020-01-02", "CS-2", "")
	if body = doGet(t, e, "/sales/"+id+"?tab=plan").Body.String(); strings.Contains(body, " data-plan-late x-data") {
		t.Fatal("전부 방문했는데 계획이 지연으로 남는다")
	}
	// 단계 복사: 계획 틀만 복사, 사이트 연결 없음, 상태 대기
	ph := planPhaseID(t, db, "시연")
	planPost(t, e, "/sales/"+id+"/phases/"+ph+"/copy", url.Values{}, nil)
	if oneVal(t, db, `SELECT COUNT(*) FROM sales_plans`) != "2" {
		t.Fatal("계획 틀이 복사되지 않았다")
	}
	if oneVal(t, db, `SELECT COUNT(*) FROM sales_plan_sites`) != "2" {
		t.Fatal("복사본에 사이트 연결이 따라갔다")
	}
	copied := oneVal(t, db, `SELECT p.plan_id FROM sales_plans p JOIN sales_packages k ON k.package_id=p.package_id JOIN sales_phases h ON h.phase_id=k.phase_id WHERE h.name LIKE '%(복사)'`)
	if oneVal(t, db, `SELECT COUNT(*) FROM sales_plan_sites WHERE plan_id=?`, copied) != "0" {
		t.Fatal("복사한 계획에 사이트가 있다")
	}
}

func TestPlanPermissionsAndClosed264(t *testing.T) {
	e, db, id, k, _ := sitePlan264(t, 1)
	ro := jwtCookieReadOnly(t, "tech")
	rec := planPost(t, e, "/sales/"+id+"/packages/"+k+"/plans", url.Values{"name": {"x"}}, ro)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("읽기 전용 계정 쓰기: %d", rec.Code)
	}
	mkPlan264(t, e, id, k, "p", "", []string{"CS-1"})
	pl := oneVal(t, db, `SELECT plan_id FROM sales_plans`)
	for _, path := range []string{"/sales/" + id + "/plans/" + pl, "/sales/" + id + "/plans/" + pl + "/sites", "/sales/" + id + "/plans/" + pl + "/delete"} {
		if rec := planPost(t, e, path, url.Values{"name": {"x"}}, ro); rec.Code != http.StatusForbidden {
			t.Fatalf("%s 읽기 전용: %d", path, rec.Code)
		}
	}
	db.Exec(`UPDATE sales_projects SET stage='closed' WHERE sales_id=?`, id)
	if rec := planPost(t, e, "/sales/"+id+"/plans/"+pl+"/delete", url.Values{}, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("종료 건 쓰기: %d", rec.Code)
	}
	if oneVal(t, db, `SELECT COUNT(*) FROM sales_plans`) != "1" {
		t.Fatal("종료 건 계획이 삭제됐다")
	}
}

func TestPlan600SitesAllNamesShown264(t *testing.T) {
	e, db, id, k, ids := sitePlan264(t, 600)
	mkPlan264(t, e, id, k, "대량", "", ids)
	if oneVal(t, db, `SELECT COUNT(*) FROM sales_plan_sites`) != "600" {
		t.Fatal("600곳이 저장되지 않았다")
	}
	for i := 1; i <= 300; i++ {
		visit264(t, e, id, "2020-01-02", fmt.Sprintf("CS-%d", i), "")
		if i == 3 {
			break // 활동 300건 POST 는 느리므로 소량만 HTTP 로, 나머지는 SQL 로
		}
	}
	for i := 4; i <= 300; i++ {
		db.Exec(`INSERT INTO sales_activities(activity_id, sales_id, activity_date, activity_type, activity_method, title, site_customer_id, created_by) VALUES(?,?,?,?,?,?,?,?)`,
			fmt.Sprintf("ACT-bulk-%d", i), id, "2020-01-02", "other", "visit", "방문", fmt.Sprintf("CS-%d", i), "t")
	}
	body := doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	if !strings.Contains(body, "방문 300/600곳") {
		t.Fatalf("600곳 집계가 맞지 않다")
	}
	if strings.Count(body, "data-plan-site=") != 600 || strings.Contains(body, "기관 정보 없음") {
		t.Fatalf("사이트 칩 %d개(600 기대) 또는 번호 대체", strings.Count(body, "data-plan-site="))
	}
	for _, n := range []int{1, 300, 600} {
		if !strings.Contains(body, fmt.Sprintf("시연학교%d<", n)) && !strings.Contains(body, fmt.Sprintf("시연학교%d ✓", n)) {
			t.Fatalf("시연학교%d 기관명이 안 보인다", n)
		}
	}
	if !strings.Contains(body, `id="plan-site-options"`) || strings.Count(body, `"name":"시연학교`) != 600 {
		t.Fatal("선택 목록 JSON 에 600곳이 없다")
	}
}

func TestSalesPlanSitesBrowser264(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	e, _, id, k, _ := sitePlan264(t, 600)
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-264"))
	_ = os.MkdirAll(shot, 0o755)
	cmd := exec.Command("node", "95_264_sales_plan_sites_browser.mjs")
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
