package handler

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/xuri/excelize/v2"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-266: 도서관 외 조직(미디어·SI·지원 조직)의 주간보고 취합, 행 없는 조직 안내, 타 조직 사업·기타 업무 행 추가.
const w266 = "/stats/company-weekly?week=2026-08-17&org="

func setup266(t *testing.T) (*echo.Echo, *Handler) {
	t.Helper()
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "cw266.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ex := func(q string, a ...interface{}) {
		if _, err := db.Exec(q, a...); err != nil {
			t.Fatal(err)
		}
	}
	for _, o := range [][2]string{{"O02", "미디어사업팀"}, {"O03", "SI사업팀"}, {"O05", "사업관리팀"}, {"O06", "전략기획팀"}} {
		ex(`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,short_name,is_active,sort_order) VALUES(?,?,?,?,1,9)`, o[0], o[0], o[1], o[1])
	}
	ex(`INSERT INTO work_projects(project_id,name,status,org_id) VALUES
		('P-MEDIA','미디어사업','active','O02'),('P-SI','SI사업','active','O03'),('P-STR1','전략사업1','active','O06')`)
	ex(`INSERT INTO work_tasks(task_id,work_type,title,status,project_id,org_id,complete_date,work_date,due_date,assignee) VALUES
		('T-SI','admin','SI행정업무','complete','P-SI','O03','2026-08-12','2026-08-12','2026-08-12','SI담당'),
		('T-SUP','support','사업관리지원업무','complete','P-MEDIA','O05','2026-08-12','2026-08-12','2026-08-12','관리담당'),
		('T-NOPRJ','admin','사업없는일업무','complete',NULL,'O05','2026-08-12','2026-08-12','2026-08-12','관리담당')`)
	ex(`INSERT INTO weekly_report_rows(row_key,sheet_row,display_name,row_kind,project_id,org_id,activity_kind,is_active,sort_order) VALUES
		('WR-SI',20,'SI사업','project','P-SI','O03','',1,0)`)
	e := echo.New()
	e.Renderer = NewRenderer()
	h := New(db)
	mountWeeklyUI(e, h)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.POST("/stats/company-weekly/rows/from-projects", h.Stats.CreateCompanyWeeklyRowsFromProjects)
	g.POST("/stats/company-weekly/rows/unlinked", h.Stats.CreateCompanyWeeklyUnlinkedRow)
	return e, h
}

func do266(t *testing.T, e *echo.Echo, method, path string, form url.Values, ck *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if form != nil {
		req = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	req.AddCookie(ck)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func TestHTTP95_266_SIAndSupportOrgAdmins(t *testing.T) {
	e, _ := setup266(t)
	si := jwtCookieOrg(t, model.RoleOrgAdmin, "O03")
	sup := jwtCookieOrg(t, model.RoleOrgAdmin, "O05")
	zero := jwtCookieOrg(t, model.RoleOrgAdmin, "O06")

	// SI 조직관리자: 행에 SI 업무가 모이고 다른 조직 업무는 없다. 행이 있으니 0행 안내는 없다.
	rec := do266(t, e, "GET", w266+"O03", nil, si)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "SI행정업무") || strings.Contains(body, "사업관리지원업무") || strings.Contains(body, "data-weekly-norows") {
		t.Fatalf("SI 보고서 오류 code=%d", rec.Code)
	}

	// 95-270: 지원 조직은 버튼을 누르지 않아도 타 조직 사업 업무·사업 없는 업무가 자동 가상 행으로 반영된다(추가 버튼은 남은 것이 있을 때만).
	body = do266(t, e, "GET", w266+"O05", nil, sup).Body.String()
	if !strings.Contains(body, "사업관리지원업무") || !strings.Contains(body, "사업없는일업무") || strings.Contains(body, "SI행정업무") {
		t.Fatal("자동 가상 행으로 O05 업무가 반영되지 않았다")
	}
	if strings.Contains(body, "data-weekly-foreign-add") || strings.Contains(body, "data-weekly-unlinked-add") {
		t.Fatal("자동 반영 뒤에는 행 추가 버튼이 남지 않아야 한다")
	}
	r := do266(t, e, "POST", "/stats/company-weekly/rows/from-projects", url.Values{"week": {"2026-08-17"}, "org": {"O05"}, "project_id": {"P-MEDIA"}, "confirm_foreign": {"1"}}, sup)
	if r.Code != http.StatusSeeOther {
		t.Fatalf("행 추가 %d", r.Code)
	}
	r = do266(t, e, "POST", "/stats/company-weekly/rows/unlinked", url.Values{"week": {"2026-08-17"}, "org": {"O05"}}, sup)
	if r.Code != http.StatusSeeOther {
		t.Fatalf("기타 업무 행 %d", r.Code)
	}
	body = do266(t, e, "GET", w266+"O05", nil, sup).Body.String()
	if !strings.Contains(body, "사업관리지원업무") || !strings.Contains(body, "사업없는일업무") || strings.Contains(body, "data-weekly-foreign-add") {
		t.Fatal("행 추가 후 O05 업무가 행에 모여야 한다")
	}
	// 엑셀도 같은 취합
	x := do266(t, e, "GET", "/stats/company-weekly/export?week=2026-08-17&org=O05&scope=team", nil, sup)
	f, err := excelize.OpenReader(bytes.NewReader(x.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	all := ""
	for _, sh := range f.GetSheetList() {
		rows, _ := f.GetRows(sh)
		for _, row := range rows {
			all += strings.Join(row, "|")
		}
	}
	if !strings.Contains(all, "사업관리지원업무") || strings.Contains(all, "SI행정업무") {
		t.Fatal("엑셀 취합이 화면과 다르다")
	}
	// 소유 조직(미디어) 보고서에는 섞이지 않는다.
	mediaBody := do266(t, e, "GET", w266+"O02", nil, jwtCookieOrg(t, model.RoleOrgAdmin, "O02")).Body.String()
	if strings.Contains(mediaBody, "사업관리지원업무") {
		t.Fatal("지원 조직 업무가 미디어 보고서에 섞였다")
	}

	// 행이 0개인 조직: 일괄 추가 안내 → 추가 → 안내 사라짐, 재실행 멱등
	body = do266(t, e, "GET", w266+"O06", nil, zero).Body.String()
	if !strings.Contains(body, "data-weekly-norows") || !strings.Contains(body, "전략사업1") {
		t.Fatal("행 없는 조직 안내가 없다")
	}
	form := url.Values{"week": {"2026-08-17"}, "org": {"O06"}, "project_id": {"P-STR1"}}
	for i := 0; i < 2; i++ {
		if r := do266(t, e, "POST", "/stats/company-weekly/rows/from-projects", form, zero); r.Code != http.StatusSeeOther {
			t.Fatalf("일괄 추가 %d", r.Code)
		}
	}
	body = do266(t, e, "GET", w266+"O06", nil, zero).Body.String()
	if strings.Contains(body, "data-weekly-norows") {
		t.Fatal("추가 후에도 안내가 남아 있다")
	}
}

func TestBrowser95_266_SupportOrgWeekly(t *testing.T) {
	e, _ := setup266(t)
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-266"))
	_ = os.MkdirAll(shot, 0o755)
	cmd := exec.Command("node", "95_266_weekly_org_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"ORG_COOKIE="+jwtCookieOrg(t, model.RoleOrgAdmin, "O05").Value, "SCREENSHOT_DIR="+shot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}
