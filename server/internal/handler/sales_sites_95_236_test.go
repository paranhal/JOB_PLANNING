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
)

// 95-236: 영업 사업 사이트별 방문 관리.

func mkSite236(t *testing.T, db *sql.DB, id, name string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO customers (customer_id, org_name, official_name, is_active, org_id, industry, addr_sido, addr_sigungu) VALUES (?,?,?,1,'O01','학교','충청남도','홍성군')`, id, name, name); err != nil {
		t.Fatal(err)
	}
}

func visitForm236(date, site string) url.Values {
	return url.Values{
		"activity_date": {date}, "activity_type": {"other"}, "activity_method": {"visit"},
		"title": {"현장 방문"}, "site_customer_id": {site},
	}
}

func progressOf236(t *testing.T, body string) string {
	t.Helper()
	i := strings.Index(body, "data-site-progress")
	if i < 0 {
		t.Fatal("사이트 진행 표시가 없다")
	}
	rest := body[i:]
	a := strings.Index(rest, ">")
	b := strings.Index(rest, "<")
	if a < 0 || b < a {
		t.Fatal("진행 표시 파싱 실패")
	}
	return strings.TrimSpace(rest[a+1 : b])
}

func TestSalesSitesRegisterVisitComplete236(t *testing.T) {
	e, db := newSalesServerDB(t)
	mkSite236(t, db, "CS-A", "가나초등학교")
	mkSite236(t, db, "CS-B", "다라초등학교")
	mkSite236(t, db, "CS-C", "마바초등학교")
	// 등록 폼에 사이트 입력란이 있다
	if body := doGet(t, e, "/sales/new").Body.String(); !strings.Contains(body, "data-sales-site-picker") || !strings.Contains(body, "sales_site_ids") || !strings.Contains(body, "data-site-bulk") {
		t.Fatal("등록 폼에 대상 사이트 입력란이 없다")
	}
	rec := doForm(t, e, "/sales", url.Values{"name": {"도서관 장비 점검 사업"}, "sales_site_id": {"CS-A", "CS-B", "CS-C", "CS-A"}})
	id := salesIDFromRedirect(t, rec.Header().Get("Location"))
	body := doGet(t, e, "/sales/"+id).Body.String()
	if got := progressOf236(t, body); got != "0/3" {
		t.Fatalf("초기 진행 %q", got)
	}
	if strings.Contains(body, "data-sites-complete") {
		t.Fatal("방문 전에 완료 배너가 보인다")
	}
	if strings.Count(body, "data-site-row") != 3 {
		t.Fatalf("중복 사이트가 합쳐지지 않았다 %d", strings.Count(body, "data-site-row"))
	}
	// 방문 활동을 사이트에 붙이면 방문 완료
	if rec := doForm(t, e, "/sales/"+id+"/activities", visitForm236("2026-08-10", "CS-A")); rec.Code != http.StatusSeeOther {
		t.Fatalf("활동 %d", rec.Code)
	}
	body = doGet(t, e, "/sales/"+id).Body.String()
	if got := progressOf236(t, body); got != "1/3" {
		t.Fatalf("1곳 방문 후 %q", got)
	}
	// 방법이 방문이 아니면 사이트에 붙지 않는다(전화)
	f := visitForm236("2026-08-11", "CS-B")
	f.Set("activity_method", "call")
	doForm(t, e, "/sales/"+id+"/activities", f)
	if got := progressOf236(t, doGet(t, e, "/sales/"+id).Body.String()); got != "1/3" {
		t.Fatalf("전화가 방문으로 쳐졌다 %q", got)
	}
	// 대상 사이트가 아닌 곳은 거부
	mkSite236(t, db, "CS-X", "엉뚱초등학교")
	rec = doFormJSON(t, e, "/sales/"+id+"/activities", visitForm236("2026-08-12", "CS-X"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("대상 아닌 사이트 활동 %d", rec.Code)
	}
	// 남은 두 곳 방문 → 완료
	doForm(t, e, "/sales/"+id+"/activities", visitForm236("2026-08-12", "CS-B"))
	doForm(t, e, "/sales/"+id+"/activities", visitForm236("2026-08-13", "CS-C"))
	body = doGet(t, e, "/sales/"+id).Body.String()
	if got := progressOf236(t, body); got != "3/3" || !strings.Contains(body, "data-sites-complete") {
		t.Fatalf("전체 방문 후 %q complete=%v", got, strings.Contains(body, "data-sites-complete"))
	}
	// 목록에도 n/m
	if lb := doGet(t, e, "/sales?display=list").Body.String(); !strings.Contains(lb, "사이트 3/3") {
		t.Fatal("목록에 사이트 진행이 없다")
	}
}

func TestSalesSiteActivityDeleteRevertsAndExclude236(t *testing.T) {
	e, db := newSalesServerDB(t)
	mkSite236(t, db, "CS-A", "가나초등학교")
	mkSite236(t, db, "CS-B", "다라초등학교")
	rec := doForm(t, e, "/sales", url.Values{"name": {"점검 사업"}, "sales_site_id": {"CS-A", "CS-B"}})
	id := salesIDFromRedirect(t, rec.Header().Get("Location"))
	doForm(t, e, "/sales/"+id+"/activities", visitForm236("2026-08-10", "CS-A"))
	var aid string
	_ = db.QueryRow(`SELECT activity_id FROM sales_activities WHERE sales_id=?`, id).Scan(&aid)
	if aid == "" {
		t.Fatal("활동이 없다")
	}
	// 활동을 지우면 미방문으로 돌아간다
	doForm(t, e, "/sales/activities/"+aid+"/delete", url.Values{})
	if got := progressOf236(t, doGet(t, e, "/sales/"+id).Body.String()); got != "0/2" {
		t.Fatalf("활동 삭제 후 %q", got)
	}
	// 제외는 사유가 필요하고, 제외하면 분모에서 빠진다
	rec = doForm(t, e, "/sales/"+id+"/sites/CS-B/exclude", url.Values{"reason": {""}})
	if !strings.Contains(rec.Header().Get("Location"), "site_warn") {
		t.Fatalf("사유 없이 제외됨 %s", rec.Header().Get("Location"))
	}
	doForm(t, e, "/sales/"+id+"/sites/CS-B/exclude", url.Values{"reason": {"폐교로 방문 불가"}})
	body := doGet(t, e, "/sales/"+id).Body.String()
	if got := progressOf236(t, body); got != "0/1" || !strings.Contains(body, "폐교로 방문 불가") {
		t.Fatalf("제외 후 %q", got)
	}
	// 제외된 사이트로 방문 기록 불가
	if rec := doFormJSON(t, e, "/sales/"+id+"/activities", visitForm236("2026-08-14", "CS-B")); rec.Code != http.StatusBadRequest {
		t.Fatalf("제외된 사이트 방문 %d", rec.Code)
	}
	// 남은 한 곳 방문 → 완료(제외 사이트는 안 봐도 됨)
	doForm(t, e, "/sales/"+id+"/activities", visitForm236("2026-08-15", "CS-A"))
	body = doGet(t, e, "/sales/"+id).Body.String()
	if got := progressOf236(t, body); got != "1/1" || !strings.Contains(body, "data-sites-complete") {
		t.Fatalf("제외 반영 완료 %q", got)
	}
	// 방문한 사이트는 제외·삭제 불가
	rec = doForm(t, e, "/sales/"+id+"/sites/CS-A/exclude", url.Values{"reason": {"잘못 추가함"}})
	if !strings.Contains(rec.Header().Get("Location"), "site_warn") {
		t.Fatalf("방문한 사이트가 제외됨 %s", rec.Header().Get("Location"))
	}
	rec = doForm(t, e, "/sales/"+id+"/sites/CS-A/remove", url.Values{})
	if !strings.Contains(rec.Header().Get("Location"), "site_warn") {
		t.Fatalf("활동이 있는 사이트가 삭제됨 %s", rec.Header().Get("Location"))
	}
	// 제외 해제 → 다시 분모에 들어간다
	doForm(t, e, "/sales/"+id+"/sites/CS-B/restore", url.Values{})
	if got := progressOf236(t, doGet(t, e, "/sales/"+id).Body.String()); got != "1/2" {
		t.Fatalf("제외 해제 후 %q", got)
	}
}

func TestSalesNoSitesShowsDashAndLegacyUnchanged236(t *testing.T) {
	e, _ := newSalesServerDB(t)
	rec := doForm(t, e, "/sales", url.Values{"name": {"사이트 없는 사업"}})
	id := salesIDFromRedirect(t, rec.Header().Get("Location"))
	body := doGet(t, e, "/sales/"+id).Body.String()
	if !strings.Contains(body, "등록된 사이트가 없습니다") {
		t.Fatal("사이트 없는 사업의 안내가 없다")
	}
	if got := progressOf236(t, body); got != "—" {
		t.Fatalf("분모 0 표시 %q", got)
	}
	if strings.Contains(body, "data-sites-complete") {
		t.Fatal("사이트가 없는데 완료 배너가 보인다")
	}
	// 활동 폼에는 방문 사이트 칸이 없다
	if strings.Contains(body, "data-activity-site") {
		t.Fatal("사이트 없는 사업의 활동 폼에 사이트 칸이 있다")
	}
	if lb := doGet(t, e, "/sales?display=list").Body.String(); strings.Contains(lb, "사이트 —") || strings.Contains(lb, "data-site-progress") {
		t.Fatal("사이트 없는 사업의 목록에 사이트 표시가 붙었다")
	}
}

func TestSalesSitesAddLaterAndLimit236(t *testing.T) {
	e, db := newSalesServerDB(t)
	mkSite236(t, db, "CS-A", "가나초등학교")
	mkSite236(t, db, "CS-B", "다라초등학교")
	rec := doForm(t, e, "/sales", url.Values{"name": {"나중에 추가"}})
	id := salesIDFromRedirect(t, rec.Header().Get("Location"))
	if rec := doForm(t, e, "/sales/"+id+"/sites", url.Values{"sales_site_id": {"CS-A", "CS-B"}}); strings.Contains(rec.Header().Get("Location"), "site_warn") {
		t.Fatalf("추가 실패 %s", rec.Header().Get("Location"))
	}
	body := doGet(t, e, "/sales/"+id).Body.String()
	if got := progressOf236(t, body); got != "0/2" || !strings.Contains(body, "data-activity-site") {
		t.Fatalf("추가 후 %q", got)
	}
	// 없는 사이트
	rec = doForm(t, e, "/sales/"+id+"/sites", url.Values{"sales_site_id": {"CS-NOPE"}})
	if !strings.Contains(rec.Header().Get("Location"), "site_warn") {
		t.Fatalf("없는 사이트 추가 %s", rec.Header().Get("Location"))
	}
	// 95-258: 100곳 상한이 없다. 101곳도 한 번에 추가된다.
	var ids []string
	for i := 0; i < 101; i++ {
		sid := "CS-L" + strings.Repeat("0", 3-len(itoaSites(i))) + itoaSites(i)
		mkSite236(t, db, sid, "한도학교"+itoaSites(i))
		ids = append(ids, sid)
	}
	rec = doForm(t, e, "/sales/"+id+"/sites", url.Values{"sales_site_id": ids})
	if strings.Contains(rec.Header().Get("Location"), "site_warn") {
		t.Fatalf("101곳 추가 실패 %s", rec.Header().Get("Location"))
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM sales_project_sites WHERE sales_id=?`, id).Scan(&n)
	if n != 2+101 {
		t.Fatalf("101곳 추가 뒤 건수 %d", n)
	}
}

func TestSalesSiteSearchAndMigration131236(t *testing.T) {
	e, db := newSalesServerDB(t)
	mkSite236(t, db, "CS-A", "가나초등학교")
	rec := doGet(t, e, "/sales/sites/search?q="+url.QueryEscape("가나"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "가나초등학교") {
		t.Fatalf("사이트 검색 %d %s", rec.Code, rec.Body.String())
	}
	for _, q := range []string{
		`SELECT COUNT(*) FROM sqlite_master WHERE name='sales_project_sites'`,
		`SELECT COUNT(*) FROM pragma_table_info('sales_activities') WHERE name='site_customer_id'`,
	} {
		var n int
		if err := db.QueryRow(q).Scan(&n); err != nil || n != 1 {
			t.Fatalf("마이그레이션 131 %s → %d err=%v", q, n, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO sales_project_sites(id, sales_id, customer_id) VALUES('a','S1','C1')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sales_project_sites(id, sales_id, customer_id) VALUES('b','S1','C1')`); err == nil {
		t.Fatal("같은 사업·사이트 중복 저장됨")
	}
}

func TestSalesSiteActivityUpdateMovesSite236(t *testing.T) {
	e, db := newSalesServerDB(t)
	mkSite236(t, db, "CS-A", "가나초등학교")
	mkSite236(t, db, "CS-B", "다라초등학교")
	rec := doForm(t, e, "/sales", url.Values{"name": {"수정 사업"}, "sales_site_id": {"CS-A", "CS-B"}})
	id := salesIDFromRedirect(t, rec.Header().Get("Location"))
	doForm(t, e, "/sales/"+id+"/activities", visitForm236("2026-08-10", "CS-A"))
	var aid string
	_ = db.QueryRow(`SELECT activity_id FROM sales_activities WHERE sales_id=?`, id).Scan(&aid)
	// 활동의 사이트를 A → B 로 고치면 방문 표시도 따라 옮겨 간다
	if rec := doForm(t, e, "/sales/activities/"+aid, visitForm236("2026-08-10", "CS-B")); rec.Code != http.StatusSeeOther {
		t.Fatalf("활동 수정 %d", rec.Code)
	}
	body := doGet(t, e, "/sales/"+id).Body.String()
	var st string
	_ = db.QueryRow(`SELECT COALESCE(site_customer_id,'') FROM sales_activities WHERE activity_id=?`, aid).Scan(&st)
	if st != "CS-B" || progressOf236(t, body) != "1/2" {
		t.Fatalf("수정 후 site=%q progress=%q", st, progressOf236(t, body))
	}
	if !strings.Contains(body, `data-site-id="CS-A" data-site-status="pending"`) || !strings.Contains(body, `data-site-id="CS-B" data-site-status="visited"`) {
		t.Fatal("사이트 상태가 옮겨 가지 않았다")
	}
	// 방법을 전화로 바꾸면 사이트가 비워진다
	f := visitForm236("2026-08-10", "CS-B")
	f.Set("activity_method", "call")
	doForm(t, e, "/sales/activities/"+aid, f)
	if got := progressOf236(t, doGet(t, e, "/sales/"+id).Body.String()); got != "0/2" {
		t.Fatalf("방법 변경 후 %q", got)
	}
}

func TestSalesSitesBrowser236(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	e, db := newSalesServerDB(t)
	mkSite236(t, db, "CS-A", "가나초등학교")
	mkSite236(t, db, "CS-B", "다라초등학교")
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-236"))
	_ = os.MkdirAll(shot, 0o755)
	cmd := exec.Command("node", "95_236_sales_sites_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"ADMIN_COOKIE="+jwtCookie(t).Value, "SCREENSHOT_DIR="+shot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}
