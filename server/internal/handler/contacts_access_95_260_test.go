package handler

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	_ "modernc.org/sqlite"

	"customer-support/internal/auditlog"
	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-260: 담당자 관리·이력은 adminOnly(코드 수정 권한)가 아니라 기준정보 권한으로 연다.

type contactsAccessServer struct {
	db    *sql.DB
	e     *echo.Echo
	users map[string]*model.User
}

func newContactsAccessServer(t *testing.T) *contactsAccessServer {
	t.Helper()
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "contacts.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ur := repository.NewUserRepo(db)
	_ = ur.EnsureAdmin(HashPassword("adminadmin"))
	us := map[string]*model.User{}
	mk := func(key, role string, ro bool) {
		u := &model.User{Username: "u_" + key, PasswordHash: HashPassword("password10"), FullName: key,
			Role: role, IsActive: true, IsReadOnly: ro, OrgID: model.OrgIDLibrary, ProfileDone: true,
			Mobile: "010-0000-0000", Email: key + "@example.test"}
		if err := ur.Create(u); err != nil {
			t.Fatal(err)
		}
		us[key] = u
	}
	mk("vision", model.RoleVisionAdmin, false)
	mk("orgadmin", model.RoleOrgAdmin, false)
	mk("tech", model.RoleTech, false)
	mk("sales", model.RoleSales, false)
	mk("support", model.RoleSupport, false)
	mk("observer", model.RoleTech, true)  // 옵저버는 직무 역할 + 읽기 전용 깃발이다
	mk("tester", model.RoleTester, false) // 테스터는 직무 역할(기본 지원)로 동작한다
	mk("clevel", model.RoleCLevel, true)

	e := echo.New()
	e.Renderer = NewRenderer()
	h := New(db)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.Use(h.Auth.GuardCLevelHidden)
	g.Use(h.Auth.RequireActiveRole)
	// main.go 와 같은 미들웨어 배선
	contactView := h.Auth.RequireContactView
	contactCreate := h.Auth.RequireContactCreate
	contactEdit := h.Auth.RequireContactEdit
	g.GET("/contacts", h.Contact.List, contactView)
	g.GET("/contacts/new", h.Contact.New, contactCreate)
	g.GET("/contacts/:id/edit", h.Contact.Edit, contactEdit)
	g.GET("/contacts/:id", h.Contact.Show, contactView)
	g.GET("/contact-history", h.ContactHistory.List, contactView)
	g.POST("/contact-history", h.ContactHistory.Create, contactCreate)
	g.GET("/api/contacts/:customer_id", h.Contact.APIContactsByCustomer, contactView)
	g.GET("/admin/users", h.Auth.UserList, h.Auth.RequireAdminMW)
	g.POST("/contacts", h.Contact.Create, contactCreate)
	g.POST("/contacts/:id/update", h.Contact.Update, contactEdit)
	g.GET("/customers/:id/tab/contacts", h.Customer.TabContacts, contactView)
	g.GET("/admin/permissions", h.Auth.PermissionsPage, h.Auth.RequireVisionOnly)
	g.POST("/admin/permissions/save", h.Auth.PermissionsSave, h.Auth.RequireVisionOnly)
	return &contactsAccessServer{db: db, e: e, users: us}
}

func TestContactsAccessMatrix95_260(t *testing.T) {
	s := newContactsAccessServer(t)
	type want struct{ list, hist, detail, newForm, api int }
	ok := want{200, 200, 404, 200, 200} // 상세는 없는 id 라 404 = 권한 통과
	deny := want{403, 403, 403, 403, 403}
	rows := map[string]want{
		"vision":   ok,
		"orgadmin": ok,
		"tech":     ok,
		"sales":    ok,
		"support":  ok,
		"observer": {200, 200, 404, 403, 200}, // 옵저버: 조회만
		"tester":   ok,
		"clevel":   deny,
	}
	for key, w := range rows {
		ck := jwtCookieUser(t, s.users[key])
		got := want{
			doGetWith(t, s.e, "/contacts", ck).Code,
			doGetWith(t, s.e, "/contact-history", ck).Code,
			doGetWith(t, s.e, "/contacts/NOPE", ck).Code,
			doGetWith(t, s.e, "/contacts/new", ck).Code,
			doGetWith(t, s.e, "/api/contacts/C-NOPE", ck).Code,
		}
		if got != w {
			t.Errorf("%s: got %+v want %+v", key, got, w)
		}
	}
}

// 등록·이력 등록(POST)은 기술·영업·행정(지원)이 실제로 통과해야 하고, 옵저버·C-Level 은 막힌다.
func TestContactHistoryWriteByRole95_260(t *testing.T) {
	s := newContactsAccessServer(t)
	for _, key := range []string{"tech", "sales", "support", "orgadmin"} {
		rec := doPostWith(t, s.e, "/contact-history", jwtCookieUser(t, s.users[key]))
		if rec.Code != http.StatusSeeOther {
			t.Errorf("%s 이력 등록 %d want 303", key, rec.Code)
		}
	}
	for _, key := range []string{"observer", "clevel"} {
		rec := doPostWith(t, s.e, "/contact-history", jwtCookieUser(t, s.users[key]))
		if rec.Code == http.StatusSeeOther && rec.Header().Get("Location") != "/contact-history" {
			t.Errorf("%s 이력 등록이 통과 loc=%s", key, rec.Header().Get("Location"))
		}
		if rec.Code == http.StatusOK {
			t.Errorf("%s 이력 등록 200", key)
		}
	}
}

// 다른 adminOnly 화면은 여전히 관리자 전용.
func TestAdminOnlyStillAdminOnly95_260(t *testing.T) {
	s := newContactsAccessServer(t)
	for _, key := range []string{"tech", "sales", "support"} {
		rec := doGetWith(t, s.e, "/admin/users", jwtCookieUser(t, s.users[key]))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s /admin/users %d want 403", key, rec.Code)
		}
	}
}

// 메뉴 노출과 라우트 판정이 같은 함수라서 어긋나지 않는다.
func TestContactsMenuMatchesRoute95_260(t *testing.T) {
	cases := []struct {
		role string
		ro   bool
		want bool
	}{
		{model.RoleVisionAdmin, false, true},
		{model.RoleOrgAdmin, false, true},
		{model.RoleTech, false, true},
		{model.RoleSales, false, true},
		{model.RoleSupport, false, true},
		{model.RoleTech, true, true}, // 옵저버(읽기 전용 깃발)
		{model.RoleCLevel, true, false},
	}
	for _, c := range cases {
		perms := model.DefaultPermissions(c.role)
		if got := contactViewAllowed(c.role, perms); got != c.want {
			t.Errorf("%s contactViewAllowed=%v want %v", c.role, got, c.want)
		}
		ctx := MenuCtx{Role: c.role, LoginRole: c.role, IsReadOnly: c.ro, Perms: perms, ShowProjects: true}
		hrefs := collectNavHrefs(FilterNav(ctx, NavDashboard, NavBadges{}).Groups)
		for _, h := range []string{"/contacts", "/contact-history"} {
			if has := containsHref(hrefs, h); has != c.want {
				t.Errorf("%s 메뉴 %s=%v want %v", c.role, h, has, c.want)
			}
		}
	}
}

// ---- 2단계: contact.* 권한 키 ----

func TestContactPermKeysRegistered95_260(t *testing.T) {
	var got []string
	for _, g := range model.PermissionGroups() {
		if g.Label == "담당자" {
			for _, it := range g.Items {
				got = append(got, it.Key)
			}
		}
	}
	want := []string{model.PermContactView, model.PermContactCreate, model.PermContactEdit}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("담당자 그룹 %v want %v", got, want)
	}
	for _, k := range want {
		if model.PermAccess(model.RoleTech, k) != model.AccessFull ||
			model.PermAccess(model.RoleSales, k) != model.AccessFull ||
			model.PermAccess(model.RoleSupport, k) != model.AccessFull ||
			model.PermAccess(model.RoleOrgAdmin, k) != model.AccessFull {
			t.Errorf("%s 기본값이 전체가 아니다", k)
		}
		if model.PermAccess(model.RoleCLevel, k) != model.AccessNone {
			t.Errorf("%s C-Level 기본값이 없음이 아니다", k)
		}
		if model.ClampCLevelAccess(k, model.AccessFull) > model.AccessView {
			t.Errorf("%s C-Level 은 조회 이하여야 한다", k)
		}
		if model.PermAccess(model.RoleTester, k) != model.AccessNone {
			t.Errorf("%s 테스터 기본값이 없음이 아니다", k)
		}
	}
}

// 기존에 master.* 만 저장된 개별 권한(contact.* 없음)도 접근을 잃지 않는다.
func TestContactLegacyMasterOnlyStillAllowed95_260(t *testing.T) {
	legacy := []string{model.PermMasterView, model.PermMasterEdit, model.PermASView}
	if !contactViewAllowed(model.RoleTech, legacy) {
		t.Error("master.view 만 가진 기존 개별 권한이 막혔다")
	}
	if contactViewAllowed(model.RoleTech, []string{model.PermASView}) {
		t.Error("master.* 도 contact.* 도 없는데 통과했다")
	}
	// 개별 지정에 담당자 항목이 있는데 view 가 없으면 뺀 것이다.
	if contactViewAllowed(model.RoleTech, []string{model.PermMasterView, model.PermContactEdit}) {
		t.Error("contact.view 를 뺀 개별 지정이 통과했다")
	}
	if !contactViewAllowed(model.RoleTech, []string{model.PermContactView}) {
		t.Error("contact.view 개별 부여가 막혔다")
	}
}

// vsadmin 이 권한 화면에서 역할을 「없음」으로 바꾸면 메뉴가 숨고 403, 되돌리면 복구, 감사 로그가 남는다.
func TestContactPermScreenSaveAndRestore95_260(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "audit.db")
	if err := auditlog.Init(logPath); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { auditlog.Close(); model.SetAccessOverrides(nil) })
	model.SetAccessOverrides(nil)

	s := newContactsAccessServer(t)
	tech := jwtCookieUser(t, s.users["tech"])
	sales := jwtCookieUser(t, s.users["sales"])
	vis := jwtVisionCookie(t)

	save := func(role, key string, acc int) {
		t.Helper()
		form := url.Values{"role": {role}, "perm_key": {key}, "access": {strconv.Itoa(acc)}, "tab": {"work"}}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/admin/permissions/save", strings.NewReader(form.Encode()))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
		req.AddCookie(vis)
		s.e.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("권한 저장 %d", rec.Code)
		}
	}
	if c := doGetWith(t, s.e, "/contacts", tech).Code; c != 200 {
		t.Fatalf("기본 %d", c)
	}
	// 권한 화면에 담당자 그룹이 보인다
	page := doGetWith(t, s.e, "/admin/permissions?tab=work", vis)
	if page.Code != 200 || !strings.Contains(page.Body.String(), "담당자 조회") {
		t.Fatalf("권한 화면에 담당자 그룹이 없다 %d", page.Code)
	}

	save(model.RoleTech, model.PermContactView, int(model.AccessNone))
	if c := doGetWith(t, s.e, "/contacts", tech).Code; c != 403 {
		t.Errorf("기술 없음 설정 후 목록 %d want 403", c)
	}
	if c := doGetWith(t, s.e, "/contacts", sales).Code; c != 200 {
		t.Errorf("영업은 영향이 없어야 한다 %d", c)
	}
	ctx := MenuCtx{Role: model.RoleTech, LoginRole: model.RoleTech, ShowProjects: true,
		Perms: model.EffectivePermissions(model.RoleTech, "")}
	if containsHref(collectNavHrefs(FilterNav(ctx, NavDashboard, NavBadges{}).Groups), "/contacts") {
		t.Error("없음 설정 후에도 메뉴가 보인다")
	}
	// 옛 master.* 개별 권한이 있어도 vsadmin 의 역할 「없음」이 우선한다.
	if contactViewAllowed(model.RoleTech, []string{model.PermMasterView}) {
		t.Error("역할 없음 설정이 master.* 호환에 밀렸다")
	}
	// 등록은 별도 키: 조회만 남기고 등록을 없음으로
	save(model.RoleTech, model.PermContactView, int(model.AccessFull))
	save(model.RoleTech, model.PermContactCreate, int(model.AccessNone))
	if c := doGetWith(t, s.e, "/contacts", tech).Code; c != 200 {
		t.Errorf("조회 복구 %d", c)
	}
	if c := doGetWith(t, s.e, "/contacts/new", tech).Code; c != 403 {
		t.Errorf("등록 없음 후 /contacts/new %d want 403", c)
	}
	save(model.RoleTech, model.PermContactCreate, int(model.AccessFull))
	if c := doGetWith(t, s.e, "/contacts/new", tech).Code; c != 200 {
		t.Errorf("되돌린 뒤 /contacts/new %d", c)
	}

	// C-Level 에게 전체를 줘도 조회 이하로 고정되고 접근은 계속 막힌다.
	save(model.RoleCLevel, model.PermContactView, int(model.AccessFull))
	clv := jwtCookieUser(t, s.users["clevel"])
	if c := doGetWith(t, s.e, "/contacts", clv).Code; c != 403 {
		t.Errorf("C-Level 목록 %d want 403", c)
	}

	auditlog.Close()
	db, err := sql.Open("sqlite", logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM access_logs WHERE detail LIKE '%contact.view%'`).Scan(&n); err != nil || n == 0 {
		t.Errorf("감사 로그에 contact.view 변경이 없다 n=%d err=%v", n, err)
	}
}

// 브라우저: 기술 계정으로 메뉴 화면이 열리고 권한 화면에 담당자 그룹이 있다(1280/390).
func TestContactsBrowser95_260(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	s := newContactsAccessServer(t)
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	s.e.Static("/static", staticDir)
	srv := httptest.NewServer(s.e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-260"))
	_ = os.MkdirAll(shot, 0o755)
	cmd := exec.Command("node", "95_260_contacts_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"TECH_COOKIE="+jwtCookieUser(t, s.users["tech"]).Value,
		"SALES_COOKIE="+jwtCookieUser(t, s.users["sales"]).Value, "SUPPORT_COOKIE="+jwtCookieUser(t, s.users["support"]).Value, "VISION_COOKIE="+jwtVisionCookie(t).Value, "SCREENSHOT_DIR="+shot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		str := string(out)
		if strings.Contains(str, "Executable doesn't exist") || strings.Contains(str, "browserType.launch") {
			t.Skip(str)
		}
		t.Fatalf("browser: %v\n%s", err, str)
	}
}

// 담당자 등록·수정·이력 등록이 기술·영업·행정(지원)으로 실제 저장되고, 옵저버·C-Level 은 저장되지 않는다. 고객 상세 담당자 탭도 확인.
func TestContactSaveByRole95_260(t *testing.T) {
	s := newContactsAccessServer(t)
	if _, err := s.db.Exec(`INSERT INTO customers (customer_id, org_name, official_name, is_active, org_id) VALUES ('C260','시험기관','시험기관',1,'O01')`); err != nil {
		t.Fatal(err)
	}
	post := func(key, path string, f url.Values) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(f.Encode()))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
		req.AddCookie(jwtCookieUser(t, s.users[key]))
		s.e.ServeHTTP(rec, req)
		return rec.Code
	}
	count := func(name string) int {
		var n int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM contacts WHERE full_name=?`, name).Scan(&n)
		return n
	}
	for _, key := range []string{"tech", "sales", "support"} {
		name := "담당자_" + key
		if c := post(key, "/contacts", url.Values{"customer_id": {"C260"}, "full_name": {name}, "status": {"active"}}); c != http.StatusSeeOther {
			t.Errorf("%s 등록 %d", key, c)
		}
		if count(name) != 1 {
			t.Fatalf("%s 담당자가 저장되지 않았다", key)
		}
		var id string
		_ = s.db.QueryRow(`SELECT contact_id FROM contacts WHERE full_name=?`, name).Scan(&id)
		if c := post(key, "/contacts/"+id+"/update", url.Values{"customer_id": {"C260"}, "full_name": {name + "수정"}, "status": {"active"}}); c != http.StatusSeeOther {
			t.Errorf("%s 수정 %d", key, c)
		}
		if count(name+"수정") != 1 {
			t.Errorf("%s 수정이 저장되지 않았다", key)
		}
		if c := doGetWith(t, s.e, "/customers/C260/tab/contacts", jwtCookieUser(t, s.users[key])).Code; c != 200 {
			t.Errorf("%s 고객 상세 담당자 탭 %d", key, c)
		}
	}
	for _, key := range []string{"observer", "clevel"} {
		name := "막힘_" + key
		post(key, "/contacts", url.Values{"customer_id": {"C260"}, "full_name": {name}})
		if count(name) != 0 {
			t.Errorf("%s 가 담당자를 저장했다", key)
		}
	}
	if c := doGetWith(t, s.e, "/customers/C260/tab/contacts", jwtCookieUser(t, s.users["clevel"])).Code; c != 403 {
		t.Errorf("C-Level 담당자 탭 %d want 403", c)
	}
}

// 개별 사용자 권한 화면(auth/users.html)에도 담당자 항목이 나온다.
func TestContactPermInUserDrawer95_260(t *testing.T) {
	s := newContactsAccessServer(t)
	rec := doGetWith(t, s.e, "/admin/users", jwtVisionCookie(t))
	if rec.Code != 200 {
		t.Fatalf("/admin/users %d", rec.Code)
	}
	body := rec.Body.String()
	for _, k := range []string{"contact.view", "contact.create", "contact.edit"} {
		if !strings.Contains(body, k) {
			t.Errorf("사용자 권한 화면에 %s 가 없다", k)
		}
	}
}
