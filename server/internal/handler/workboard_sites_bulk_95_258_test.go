package handler

import (
	"encoding/json"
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

	"customer-support/internal/appclock"
	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-258(확대): 업무 등록·업무 상세 사이트 — 100곳 제한 해제, 고객 구분별 일괄 선택, 쉼표 단일 필드.

// seedBulkProject258 고객 n곳(학교)과 이 고객을 모두 등록한 사업 WPB 를 만든다.
func seedBulkProject258(t *testing.T, v env257, n int) {
	t.Helper()
	tx, err := v.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO work_projects(project_id,name,status,org_id) VALUES ('WPB','대량 사이트 사업','active','O01')`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("CW%05d", i)
		ind := "학교"
		if i%10 == 0 {
			ind = "도서관"
		}
		if _, err := tx.Exec(`INSERT INTO customers (customer_id, org_name, official_name, is_active, org_id, industry, addr_sido, addr_sigungu) VALUES (?,?,?,1,'O01',?,'충청남도','홍성군')`, id, fmt.Sprintf("작업학교%05d", i), fmt.Sprintf("작업학교%05d", i), ind); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO project_sites(id,project_id,customer_id,site_name,org_id,is_active,status,sort_order) VALUES (?,?,?,?,'O01',1,'in_progress',?)`, "PSW"+id, "WPB", id, fmt.Sprintf("작업학교%05d", i), i); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func wIDs258(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("CW%05d", i)
	}
	return out
}

func pwForm258(v env257, title string, sites []string, csv bool) url.Values {
	st, en := v.slot()
	f := url.Values{
		"work_type": {"project_work"}, "title": {title}, "work_subtype": {"build"}, "work_date": {v.day}, "due_date": {v.day},
		"start_time": {st}, "end_time": {en}, "assignee": {v.oa.FullName}, "link_target": {"project"}, "project_id": {"WPB"},
		"compose_kind": {"sites"}, "redirect": {"/workboard/board"},
	}
	if csv {
		f.Set("site_ids", strings.Join(sites, ","))
	} else {
		f["site_id"] = sites
	}
	return f
}

type wbrowse258 struct {
	Total int `json:"total"`
	Items []struct {
		ID, Name string
		Industry string `json:"industry"`
	} `json:"items"`
	IDs []struct {
		ID string `json:"id"`
	} `json:"ids"`
}

func (v env257) browse(t *testing.T, u *model.User, q string) (int, wbrowse258) {
	t.Helper()
	rec := v.get(t, u, "/workboard/sites/browse?"+q, false)
	var out wbrowse258
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("browse JSON %v %s", err, rec.Body.String())
		}
	}
	return rec.Code, out
}

func TestTaskSitesOver100AndCSV258(t *testing.T) {
	v := setup257(t)
	seedBulkProject258(t, v, 3000)
	for _, n := range []int{150, 1000, 3000} {
		title := fmt.Sprintf("사이트 %d곳 작업", n)
		st := appclock.Now()
		rec := v.post(t, v.oa, pwForm258(v, title, wIDs258(n), true))
		el := appclock.Now().Sub(st)
		ok303(t, rec, title)
		id := v.taskID(title)
		if got := v.n(`SELECT COUNT(*) FROM work_task_sites WHERE task_id=?`, id); got != n {
			t.Fatalf("%d곳 저장 건수 %d", n, got)
		}
		t.Logf("업무 등록(작업 수행·사이트 구성) %d곳 저장 %v", n, el)
	}
	// 반복 필드(옛 방식)도 100곳을 넘어 저장된다
	ok303(t, v.post(t, v.oa, pwForm258(v, "반복 필드 200곳", wIDs258(200), false)), "반복 필드")
	if got := v.n(`SELECT COUNT(*) FROM work_task_sites WHERE task_id=?`, v.taskID("반복 필드 200곳")); got != 200 {
		t.Fatalf("반복 필드 200곳 %d", got)
	}
	// 행정 업무(사업 연결·사이트 구성)에서도 같다
	a := v.base("행정 300곳")
	a.Set("link_target", "project")
	a.Set("project_id", "WPB")
	a.Set("compose_kind", "sites")
	a.Set("site_ids", strings.Join(wIDs258(300), ","))
	ok303(t, v.post(t, v.oa, a), "행정 사이트")
	if got := v.n(`SELECT COUNT(*) FROM work_task_sites WHERE task_id=?`, v.taskID("행정 300곳")); got != 300 {
		t.Fatalf("행정 300곳 %d", got)
	}
}

// 업무 상세 경로: 이미 있는 작업 수행 업무에 사이트를 100곳 넘게 더한다(site_ids CSV). 사업 밖 사이트는 거부한다.
func TestTaskDetailAddSitesOver100258(t *testing.T) {
	v := setup257(t)
	seedBulkProject258(t, v, 400)
	f := pwForm258(v, "상세 추가 작업", nil, true)
	f.Set("compose_kind", "single")
	f.Del("site_ids")
	ok303(t, v.post(t, v.oa, f), "작업 등록")
	id := v.taskID("상세 추가 작업")
	post := func(csv string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://localhost/workboard/tasks/"+id+"/action/sites", strings.NewReader(url.Values{"site_ids": {csv}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(jwtCookieVerified(t, v.oa))
		rec := httptest.NewRecorder()
		v.e.ServeHTTP(rec, req)
		return rec
	}
	if rec := post(strings.Join(wIDs258(250), ",")); rec.Code != http.StatusSeeOther || strings.Contains(rec.Header().Get("Location"), "err") {
		t.Fatalf("250곳 추가 %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if got := v.n(`SELECT COUNT(*) FROM work_task_sites WHERE task_id=?`, id); got != 250 {
		t.Fatalf("상세 추가 건수 %d", got)
	}
	// 더 보태도 합쳐서 정확히 유지된다(250 + 150 = 400, 중복은 한 번)
	post(strings.Join(wIDs258(400), ","))
	if got := v.n(`SELECT COUNT(*) FROM work_task_sites WHERE task_id=?`, id); got != 400 {
		t.Fatalf("이어서 추가 건수 %d", got)
	}
}

func TestTaskSitesForgeryWithCSV258(t *testing.T) {
	v := setup257(t)
	seedBulkProject258(t, v, 120)
	count := func(title string) int { return v.n(`SELECT COUNT(*) FROM work_tasks WHERE title=?`, title) }
	// 사업 밖 사이트(타 사업의 C9) · 없는 고객 · 중복 → 거부, 아무것도 저장되지 않는다
	for title, ids := range map[string][]string{
		"거부 타 사업 사이트": append(wIDs258(120), "C9"),
		"거부 없는 고객":    append(wIDs258(5), "CW-NOPE"),
	} {
		if rec := v.post(t, v.oa, pwForm258(v, title, ids, true)); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", title, rec.Code)
		}
		if count(title) != 0 || v.n(`SELECT COUNT(*) FROM work_task_sites`) != 0 {
			t.Fatalf("%s: 부분 저장이 남았다", title)
		}
	}
	// 같은 기관을 두 번 보내면 종전처럼 거부한다(화면에서는 중복 선택이 되지 않는다)
	if rec := v.post(t, v.oa, pwForm258(v, "거부 중복 ID", []string{"CW00001", "CW00001", "CW00002"}, true)); rec.Code != http.StatusBadRequest || count("거부 중복 ID") != 0 {
		t.Fatalf("중복 ID %d", rec.Code)
	}
}

func TestTaskSitesBrowseScopeAndFilters258(t *testing.T) {
	v := setup257(t)
	seedBulkProject258(t, v, 230) // 도서관 23곳(10의 배수) · 학교 207곳
	_, p := v.browse(t, v.oa, "project_id=WPB")
	if p.Total != 230 || len(p.Items) != 50 {
		t.Fatalf("사업 범위 total=%d len=%d", p.Total, len(p.Items))
	}
	_, lib := v.browse(t, v.oa, "project_id=WPB&industry="+url.QueryEscape("도서관"))
	if lib.Total != 23 {
		t.Fatalf("사업+도서관 %d", lib.Total)
	}
	_, ids := v.browse(t, v.oa, "project_id=WPB&industry="+url.QueryEscape("학교")+"&ids_only=1")
	if len(ids.IDs) != 207 {
		t.Fatalf("ids_only %d", len(ids.IDs))
	}
	// 다른 사업의 사이트는 나오지 않는다(WP1 에는 C1·C2 만)
	_, other := v.browse(t, v.oa, "project_id=WP1")
	if other.Total != 2 {
		t.Fatalf("WP1 사이트 %d", other.Total)
	}
	// 사업 없이 조건도 없으면 목록을 주지 않는다. 구분이나 검색어를 주면 사업과 무관하게 고객을 찾는다.
	if _, none := v.browse(t, v.oa, ""); none.Total != 0 {
		t.Fatalf("조건 없는 browse %d", none.Total)
	}
	if _, free := v.browse(t, v.oa, "industry="+url.QueryEscape("학교")); free.Total < 207 {
		t.Fatalf("사업 없는 구분 검색 %d", free.Total)
	}
	// 없는 사업·알 수 없는 구분 → 400
	if code, _ := v.browse(t, v.oa, "project_id=NOPE"); code != http.StatusBadRequest {
		t.Fatalf("없는 사업 %d", code)
	}
	if code, _ := v.browse(t, v.oa, "industry="+url.QueryEscape("외계인")); code != http.StatusBadRequest {
		t.Fatalf("알 수 없는 구분 %d", code)
	}
	// 읽기 전용은 403
	ro := &model.User{Username: "ro258w", PasswordHash: HashPassword("pw"), FullName: "읽기", Role: model.RoleTech, IsActive: true, OrgID: "O01", ProfileDone: true, IsReadOnly: true}
	if err := newUserRepo258(v).Create(ro); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/workboard/sites/browse?project_id=WPB", nil)
	req.AddCookie(jwtCookieVerified(t, ro))
	v.e.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("읽기 전용 %d", rec.Code)
	}
}

// 업무 상세·사업 사이트 불러오기 경로(site_ids CSV → site_id)도 같은 헬퍼를 쓴다.
func TestExpandSiteIDsCSV258(t *testing.T) {
	e := newExpandEcho()
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(url.Values{"site_ids": {"A, B ,,C"}, "site_id": {"D"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	expandSiteIDsCSV(c)
	got := strings.Join(c.Request().Form["site_id"], ",")
	if got != "D,A,B,C" || len(c.Request().Form["site_ids"]) != 0 {
		t.Fatalf("expand %q", got)
	}
	// 필드가 없으면 건드리지 않는다
	req2 := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("site_id=Z"))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c2 := e.NewContext(req2, httptest.NewRecorder())
	expandSiteIDsCSV(c2)
	if strings.Join(c2.Request().Form["site_id"], ",") != "Z" {
		t.Fatal("필드 없는 요청이 바뀌었다")
	}
}

func TestTaskPagesNoMax100Text258(t *testing.T) {
	v := setup257(t)
	seedBulkProject258(t, v, 3)
	rec := v.get(t, v.oa, "/workboard/new-work/form?kind=project_work&date="+v.day, true)
	b := rec.Body.String()
	if strings.Contains(b, "최대 100곳") || strings.Contains(b, "max: 100") {
		t.Fatal("업무 등록 폼에 100곳 제한 문구/설정이 남았다")
	}
	if !strings.Contains(b, "bulk: true") {
		t.Fatal("업무 등록 폼이 일괄 선택 모드가 아니다")
	}
	// 공통 블록의 사이트 구성에 일괄 선택기가 들어 있다(사이트 구성을 고르면 나타나는 영역)
	if !strings.Contains(b, "data-site-bulk-task") || !strings.Contains(b, `name="site_ids"`) {
		t.Fatal("일괄 선택기가 없다")
	}
	// AS 접수 추가 사이트는 종전 규칙(20건)을 그대로 쓴다
	asf := v.get(t, v.oa, "/workboard/new-work/form?kind=as&date="+v.day, true).Body.String()
	if strings.Contains(asf, "data-site-bulk-task") {
		t.Fatal("AS 폼이 일괄 선택 모드가 됐다")
	}
}

// ── 브라우저: 업무 등록(사이트 구성)에서 일괄 선택 후 저장 (1280/390) ──

func TestTaskBulkPickerBrowser258(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	v := setup257(t)
	seedBulkProject258(t, v, 320)
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	v.e.Static("/static", staticDir)
	srv := httptest.NewServer(v.e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-258"))
	_ = os.MkdirAll(shot, 0o755)
	cmd := exec.Command("node", "95_258_task_bulk_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL, "AUTH_COOKIE="+jwtCookieVerified(t, v.oa).Value, "SCREENSHOT_DIR="+shot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
	if got := v.n(`SELECT COUNT(*) FROM work_task_sites WHERE task_id=?`, v.taskID("브라우저 일괄 1280")); got != 320 {
		t.Fatalf("브라우저로 저장한 사이트 %d (320 이어야 한다)", got)
	}
}

func newUserRepo258(v env257) *repository.UserRepo { return repository.NewUserRepo(v.db) }

func newExpandEcho() *echo.Echo { return echo.New() }
