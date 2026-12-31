package handler

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v4"
	"github.com/xuri/excelize/v2"

	"customer-support/internal/appclock"
	"customer-support/internal/model"
	"customer-support/internal/repository"
	"customer-support/internal/service/xlsximport"
)

type mnt294App struct {
	e          *echo.Echo
	db         *sql.DB
	h          *Handler
	repo       *repository.MaintenanceRepo
	prev, next *model.MaintenancePlan
}

func newMnt294App(t *testing.T) mnt294App {
	t.Helper()
	pinAppClock(t, time.Date(2026, 12, 31, 9, 0, 0, 0, time.Local))
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "m294.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	repository.NewUserRepo(db).EnsureAdmin(HashPassword("admin"))
	ex := func(q string, args ...interface{}) {
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	repo := repository.NewMaintenanceRepo(db)
	for _, c := range [][2]string{{"c1", "가나도서관"}, {"c2", "다라도서관"}, {"c3", "마바도서관"}} {
		ex(`INSERT INTO customers (customer_id, org_name, official_name, is_active, org_id) VALUES (?,?,?,1,'O01')`, c[0], c[1], c[1])
		if err := repo.UpsertSiteConfig(&model.MaintenanceSiteConfig{CustomerID: c[0], ShortName: c[1], Region: "세종", HasKlas: true, InspectionCycle: "monthly"}); err != nil {
			t.Fatal(err)
		}
	}
	ex(`INSERT INTO work_projects(project_id,name,plan_year,status,org_id) VALUES ('PA','2026년 사업A',2026,'active','O01'),('PB','2026년 사업B',2026,'active','O01')`)
	prev, err := repo.CreatePlanForOrg("O01", 2026, "2026년 정기점검")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range [][3]string{{"c1", "PA", "2026-11-10"}, {"c2", "PA", "2026-11-11"}, {"c1", "PB", "2026-11-12"}} {
		if err := repo.InsertVisitFull(model.MaintenanceVisit{PlanID: prev.PlanID, VisitDate: v[2], CustomerID: v[0], ProjectID: v[1], ProductType: "KLAS"}); err != nil {
			t.Fatal(err)
		}
	}
	next, err := repo.CreatePlanForOrg("O01", 2027, "2027년 정기점검")
	if err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	e.Renderer = NewRenderer()
	h := New(db)
	adminOnly := h.Auth.RequireAdminMW
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	m := g.Group("/maintenance")
	m.GET("/import", h.Maintenance.SiteImportPage, adminOnly)
	m.POST("/import", h.Maintenance.SiteImportApply, adminOnly)
	m.GET("/import/template.xlsx", h.Maintenance.SiteImportTemplate, adminOnly)
	m.GET("/import/xlsx", h.Maintenance.SiteImportXlsxPage, adminOnly)
	m.POST("/import/xlsx", h.Maintenance.SiteImportXlsxPreview, adminOnly)
	m.POST("/import/xlsx/apply", h.Maintenance.SiteImportXlsxApply, adminOnly)
	m.POST("/import/xlsx/errors", h.Maintenance.SiteImportXlsxErrors, adminOnly)
	m.GET("/contracts", h.Maintenance.ProjectContracts, adminOnly)
	m.GET("/contracts/:site_id", h.Maintenance.SiteContracts, adminOnly)
	m.POST("/contracts/:site_id", h.Maintenance.SaveSiteContract, adminOnly)
	m.GET("/:id/generate", h.Maintenance.GenerateConfirm, adminOnly)
	m.POST("/:id/generate", h.Maintenance.GenerateAuto, adminOnly)
	m.GET("/:id/manage", h.Maintenance.ManagePlan)
	m.POST("/:id/bulk-delete", h.Maintenance.BulkDeleteVisits, adminOnly)
	m.GET("/:id", h.Maintenance.ShowPlan)
	return mnt294App{e, db, h, repo, prev, next}
}

func orgAdmin294(t *testing.T) *http.Cookie {
	t.Helper()
	s, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"user_id": "admin-id", "username": "admin", "role": "org_admin", "name": "조직관리자", "org_id": "O01",
		"exp": appclock.Now().Add(24 * 365 * time.Hour).Unix(),
	}).SignedString([]byte("cs-system-jwt-secret-2026"))
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: "token", Value: s, Path: "/"}
}

func (a mnt294App) count(t *testing.T, q string, args ...interface{}) int {
	t.Helper()
	var n int
	if err := a.db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// filled294 내려받는 양식에 정상 1행과 필수 누락 1행을 채운 파일.
func filled294(t *testing.T, a mnt294App) []byte {
	t.Helper()
	specs, codes, _ := a.h.Maintenance.siteColumns("O01")
	body, err := xlsximport.Template(specs, codes)
	if err != nil {
		t.Fatal(err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	product := a.h.Maintenance.importProductNames("O01")[0]
	_ = f.SetSheetRow(xlsximport.SheetInput, "A2", &[]string{"엑셀도서관", "세종", product, "월", "", "", "", "", "", "", "K-1", "2027-01-01", "2027-12-31", "1,200,000", "예"})
	_ = f.SetSheetRow(xlsximport.SheetInput, "A3", &[]string{"누락도서관", "", product, "월"})
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestHTTP95_294_PagesPermissionsAndUpload(t *testing.T) {
	a := newMnt294App(t)
	ck := orgAdmin294(t)

	page := manageGet(t, a.e, "/maintenance/import?org=O01&year=2027&src=PA&src=PB", ck)
	if page.Code != http.StatusOK {
		t.Fatalf("status=%d %s", page.Code, page.Body.String())
	}
	for _, want := range []string{"가나도서관", "다라도서관", "2027년 사업A", "곳 가져오기", "+ 신규 사이트", `id="page-back"`} {
		if !strings.Contains(page.Body.String(), want) {
			t.Fatalf("%q 없음", want)
		}
	}
	if rec := manageGet(t, a.e, "/maintenance/import?org=O01&year=2027", jwtCookieRole(t, "tech")); rec.Code != http.StatusForbidden {
		t.Fatalf("기술담당 %d", rec.Code)
	}
	if rec := manageGet(t, a.e, "/maintenance/import?org=O03&year=2027", ck); rec.Code != http.StatusForbidden {
		t.Fatalf("타 조직 %d", rec.Code)
	}
	if rec := manageGet(t, a.e, "/maintenance/import/template.xlsx?org=O01&year=2027", ck); rec.Code != http.StatusOK {
		t.Fatalf("양식 %d", rec.Code)
	}

	// 업로드만으로는 DB가 바뀌지 않는다.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range map[string]string{"org": "O01", "year": "2027", "dest": "new", "new_name": "엑셀 사업"} {
		_ = mw.WriteField(k, v)
	}
	fw, _ := mw.CreateFormFile("file", "a.xlsx")
	_, _ = fw.Write(filled294(t, a))
	_ = mw.Close()
	before := a.count(t, `SELECT (SELECT COUNT(*) FROM customers)+(SELECT COUNT(*) FROM project_sites)+(SELECT COUNT(*) FROM work_projects)`)
	req := httptest.NewRequest(http.MethodPost, "http://localhost/maintenance/import/xlsx", &body)
	req.Header.Set(echo.HeaderContentType, mw.FormDataContentType())
	req.AddCookie(ck)
	rec := httptest.NewRecorder()
	a.e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "3행: 시·도 없음") || !strings.Contains(rec.Body.String(), "신규 등록") {
		t.Fatalf("미리보기 %d %s", rec.Code, rec.Body.String())
	}
	if after := a.count(t, `SELECT (SELECT COUNT(*) FROM customers)+(SELECT COUNT(*) FROM project_sites)+(SELECT COUNT(*) FROM work_projects)`); after != before {
		t.Fatalf("업로드가 DB를 바꿨다 %d→%d", before, after)
	}

	// 가져오기 적용 → 계약 화면
	form := url.Values{"org": {"O01"}, "year": {"2027"}, "src": {"PA"}, "dest_PA": {"new"}, "name_PA": {"2027년 사업A"},
		"site": {"s|PA|c1", "s|PB|c1", "s|PA|없는고객"}}
	if rec := managePost(t, a.e, "/maintenance/import", form, ck); rec.Code != http.StatusSeeOther {
		t.Fatalf("적용 %d %s", rec.Code, rec.Body.String())
	}
	if n := a.count(t, `SELECT COUNT(*) FROM project_site_mnt_items`); n != 1 {
		t.Fatalf("후보 밖 키는 무시해야 한다: %d", n)
	}
	var site, project string
	if err := a.db.QueryRow(`SELECT id, project_id FROM project_sites WHERE customer_id='c1'`).Scan(&site, &project); err != nil {
		t.Fatal(err)
	}
	bad := url.Values{"start_date": {"2027-02-01"}, "end_date": {"2027-01-01"}, "amount": {"1,000"}}
	if rec := managePost(t, a.e, "/maintenance/contracts/"+site, bad, ck); !strings.Contains(rec.Header().Get("Location"), "err=") {
		t.Fatalf("날짜 역전 %s", rec.Header().Get("Location"))
	}
	good := url.Values{"contract_no": {"K-9"}, "start_date": {"2027-01-01"}, "end_date": {"2027-12-31"}, "amount": {"1,200,000"}}
	managePost(t, a.e, "/maintenance/contracts/"+site, good, ck)
	if n := a.count(t, `SELECT amount FROM project_site_contracts WHERE project_site_id=?`, site); n != 1200000 {
		t.Fatalf("금액 %d", n)
	}
	view := manageGet(t, a.e, "/maintenance/contracts/"+site, ck)
	if view.Code != http.StatusOK || !strings.Contains(view.Body.String(), "1,200,000원") {
		t.Fatalf("계약 화면 %d %s", view.Code, view.Body.String())
	}
	list := manageGet(t, a.e, "/maintenance/contracts?project_id="+project, ck)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "가나도서관") {
		t.Fatalf("계약 목록 %d", list.Code)
	}
	if _, err := a.db.Exec(`UPDATE project_sites SET org_id='O01' WHERE id=?`, site); err != nil {
		t.Fatal(err)
	}
	mng := manageGet(t, a.e, "/maintenance/"+a.next.PlanID+"/manage?preview=delete&month=1", ck)
	if mng.Code != http.StatusOK || !strings.Contains(mng.Body.String(), "조건에 맞는 방문 0건") {
		t.Fatalf("삭제 미리보기 %d %s", mng.Code, mng.Body.String())
	}
}

func Test95_294_Browser(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	a := newMnt294App(t)
	file := filepath.Join(t.TempDir(), "sites.xlsx")
	if err := os.WriteFile(file, filled294(t, a), 0o600); err != nil {
		t.Fatal(err)
	}
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	a.e.Static("/static", staticDir)
	srv := httptest.NewServer(a.e)
	t.Cleanup(srv.Close)
	cmd := exec.Command("node", "95_294_mnt_sites_browser.mjs")
	cmd.Dir = filepath.Join(staticDir, "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"AUTH_COOKIE="+orgAdmin294(t).Value, "PLAN_ID="+a.next.PlanID, "XLSX="+file, "SHOT_DIR="+os.Getenv("SHOT_DIR"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
	t.Log(string(out))
	if n := a.count(t, `SELECT COUNT(*) FROM maintenance_visits WHERE plan_id=?`, a.next.PlanID); n != 0 {
		t.Fatalf("삭제 후 방문 %d", n)
	}
	if n := a.count(t, `SELECT COUNT(*) FROM project_site_contracts`); n != 1 {
		t.Fatalf("엑셀 계약 %d", n)
	}
}

// §8-4 매칭 3경우(1곳·여러 곳·없음)와 「주기 다름」은 고른 경우에만 덮어쓴다.
func TestHTTP95_294_XlsxMatchAndCycle(t *testing.T) {
	a := newMnt294App(t)
	ck := orgAdmin294(t)
	for _, id := range []string{"d1", "d2"} {
		if _, err := a.db.Exec(`INSERT INTO customers (customer_id, org_name, official_name, is_active, org_id) VALUES (?,'동명도서관','동명도서관',1,'O01')`, id); err != nil {
			t.Fatal(err)
		}
	}
	product := a.h.Maintenance.importProductNames("O01")[0]
	row := func(n int, name string) xlsximport.Row {
		return xlsximport.Row{N: n, Values: map[string]string{"name": name, "sido": "세종", "product": product, "cycle": "분기"}}
	}
	payload, err := json.Marshal([]xlsximport.Row{row(2, "가나도서관"), row(3, "동명도서관"), row(4, "없는도서관"), row(5, "다라도서관")})
	if err != nil {
		t.Fatal(err)
	}
	specs, _, _ := a.h.Maintenance.siteColumns("O01")
	var rows []xlsximport.Row
	_ = json.Unmarshal(payload, &rows)
	evals, err := a.h.Maintenance.evalSiteRows("O01", specs, rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(evals[0].matches) != 1 || evals[0].cycle != "monthly" || len(evals[1].matches) != 2 || len(evals[2].matches) != 0 {
		t.Fatalf("매칭 %+v", evals)
	}
	// 3행은 고객을 고르지 않고, 4행은 「신규 등록」을 고르지 않는다. 덮어쓰기는 2행만.
	form := url.Values{"org": {"O01"}, "year": {"2027"}, "dest": {"new"}, "new_name": {"엑셀 사업"},
		"payload": {string(payload)}, "row": {"2", "3", "4", "5"}, "overwrite": {"2"}}
	rec := managePost(t, a.e, "/maintenance/import/xlsx/apply", form, ck)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("적용 %d %s", rec.Code, rec.Body.String())
	}
	if n := a.count(t, `SELECT COUNT(*) FROM project_site_mnt_items`); n != 2 {
		t.Fatalf("등록 %d %s", n, rec.Header().Get("Location"))
	}
	cycle := func(id string) (s string) {
		_ = a.db.QueryRow(`SELECT inspection_cycle FROM maintenance_site_config WHERE customer_id=?`, id).Scan(&s)
		return
	}
	if cycle("c1") != "quarterly" || cycle("c2") != "monthly" {
		t.Fatalf("주기 c1=%s c2=%s", cycle("c1"), cycle("c2"))
	}
	if errs := managePost(t, a.e, "/maintenance/import/xlsx/errors", form, ck); errs.Code != http.StatusOK {
		t.Fatalf("오류 파일 %d", errs.Code)
	}
}
