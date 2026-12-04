package handler

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-260: 담당자 관리·이력은 adminOnly(코드 수정 권한)가 아니라 기준정보 권한으로 연다.

type contactsAccessServer struct {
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
			Role: role, IsActive: true, IsReadOnly: ro, OrgID: model.OrgIDLibrary, ProfileDone: true}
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
	mk("observer", model.RoleTech, true) // 옵저버는 직무 역할 + 읽기 전용 깃발이다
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
	masterWrite := h.Auth.RequireMasterWrite
	g.GET("/contacts", h.Contact.List, contactView)
	g.GET("/contacts/new", h.Contact.New, masterWrite)
	g.GET("/contacts/:id", h.Contact.Show, contactView)
	g.GET("/contact-history", h.ContactHistory.List, contactView)
	g.POST("/contact-history", h.ContactHistory.Create, masterWrite)
	g.GET("/api/contacts/:customer_id", h.Contact.APIContactsByCustomer, contactView)
	g.GET("/admin/users", h.Auth.UserList, h.Auth.RequireAdminMW)
	return &contactsAccessServer{e: e, users: us}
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
