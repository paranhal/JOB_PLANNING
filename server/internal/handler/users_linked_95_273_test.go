package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-273: 조직관리자 계정에 실제 사용자 연결. 비전관리자만 바꿀 수 있고 서버가 후보를 검증한다.
type linked273 struct {
	e       *echo.Echo
	users   *repository.UserRepo
	acct    *model.User // 조직관리자 계정 (O01)
	real    *model.User // 같은 조직 활성 일반
	other   *model.User // 다른 조직 일반
	off     *model.User // 비활성
	admin2  *model.User // 관리 등급
	general *model.User // 일반 계정
}

func setup273(t *testing.T) *linked273 {
	t.Helper()
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "lk273.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	users := repository.NewUserRepo(db)
	_ = users.EnsureAdmin(HashPassword("adminadmin"))
	if _, err := db.Exec(`INSERT INTO orgs(org_id,org_no,org_name,sort_order) VALUES('O02','O02','이팀',2)`); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	e.Renderer = NewRenderer()
	h := New(db)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.POST("/users/:id/update", h.Auth.UserUpdate)
	g.GET("/users", h.Auth.UserList)
	mk := func(name, role, org string, active bool) *model.User {
		u := &model.User{Username: name, PasswordHash: HashPassword("password10"), FullName: name + "이름", Role: role, IsActive: active, OrgID: org, ProfileDone: true}
		if err := users.Create(u); err != nil {
			t.Fatal(err)
		}
		if !active {
			u.IsActive = false
			if err := users.Update(u); err != nil {
				t.Fatal(err)
			}
		}
		return u
	}
	return &linked273{
		e: e, users: users,
		acct:    mk("acct273", model.RoleOrgAdmin, "O01", true),
		real:    mk("real273", model.RoleTech, "O01", true),
		other:   mk("other273", model.RoleTech, "O02", true),
		off:     mk("off273", model.RoleTech, "O01", false),
		admin2:  mk("adm273", model.RoleOrgAdmin, "O01", true),
		general: mk("gen273", model.RoleSales, "O01", true),
	}
}

func (l *linked273) post(t *testing.T, target *model.User, grade, linked string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{"full_name": {target.FullName}, "admin_grade": {grade}, "org_id": {target.OrgID}, "is_active": {"1"}, "prev_role": {target.Role}}
	if grade == "none" {
		form.Set("job", model.RoleSales)
	}
	if linked != "<omit>" {
		form.Set("linked_user_id", linked)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/users/"+target.UserID+"/update", strings.NewReader(form.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	req.AddCookie(cookie)
	l.e.ServeHTTP(rec, req)
	return rec
}

func (l *linked273) linked(t *testing.T, u *model.User) string {
	t.Helper()
	got, err := l.users.GetByID(u.UserID)
	if err != nil || got == nil {
		t.Fatal(err)
	}
	return got.LinkedUserID
}

func Test95_273_VisionAdminLinks(t *testing.T) {
	l := setup273(t)
	vis := jwtCookieRole(t, model.RoleVisionAdmin)
	rec := l.post(t, l.acct, "org", l.real.UserID, vis)
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "ok=") {
		t.Fatalf("성공해야 함 %d %s", rec.Code, loc)
	}
	if l.linked(t, l.acct) != l.real.UserID {
		t.Fatal("연결 저장 안 됨")
	}
	if !logHas(t, "실제 사용자 연결: (없음) → "+l.real.FullName) {
		t.Fatal("감사 문구가 없다")
	}
	// 해제
	rec = l.post(t, l.acct, "org", "", vis)
	if l.linked(t, l.acct) != "" {
		t.Fatalf("해제 안 됨 %s", rec.Header().Get("Location"))
	}
	if !logHas(t, "실제 사용자 연결: "+l.real.FullName+" → (없음)") {
		t.Fatal("해제 감사 문구가 없다")
	}
	// 필드가 없으면(다른 폼) 기존 값 유지
	l.post(t, l.acct, "org", l.real.UserID, vis)
	l.post(t, l.acct, "org", "<omit>", vis)
	if l.linked(t, l.acct) != l.real.UserID {
		t.Fatal("필드 생략 시 기존 값을 유지해야 한다")
	}
}

func Test95_273_RejectsInvalidCandidates(t *testing.T) {
	l := setup273(t)
	vis := jwtCookieRole(t, model.RoleVisionAdmin)
	cases := map[string]struct {
		id   string
		want string
	}{
		"다른 조직": {l.other.UserID, "같은 조직"},
		"비활성":   {l.off.UserID, "비활성"},
		"관리 등급": {l.admin2.UserID, "관리 등급"},
		"자기 자신": {l.acct.UserID, "자기 자신"},
		"없는 ID": {"U-없음-273", "찾을 수 없"},
	}
	for name, c := range cases {
		rec := l.post(t, l.acct, "org", c.id, vis)
		loc, _ := url.QueryUnescape(rec.Header().Get("Location"))
		if !strings.Contains(loc, "err=") || !strings.Contains(loc, c.want) {
			t.Errorf("%s: 한글 오류가 필요 %q", name, loc)
		}
		if l.linked(t, l.acct) != "" {
			t.Errorf("%s: 저장되면 안 됨", name)
		}
	}
}

func Test95_273_NonVisionCannotChange(t *testing.T) {
	l := setup273(t)
	vis := jwtCookieRole(t, model.RoleVisionAdmin)
	// 조직관리자(편집자)가 조작해서 보낸다.
	orgAdminCk := jwtCookieUserClaims(t, l.admin2)
	l.post(t, l.acct, "org", l.real.UserID, orgAdminCk)
	if l.linked(t, l.acct) != "" {
		t.Fatal("조직관리자가 연결을 바꿨다")
	}
	// 일반 계정(편집 권한 없음)
	l.post(t, l.acct, "org", l.real.UserID, jwtCookieUserClaims(t, l.general))
	if l.linked(t, l.acct) != "" {
		t.Fatal("일반 계정이 연결을 바꿨다")
	}
	// 이미 연결돼 있으면 조직관리자가 해제하려 해도 유지
	l.post(t, l.acct, "org", l.real.UserID, vis)
	l.post(t, l.acct, "org", "", orgAdminCk)
	if l.linked(t, l.acct) != l.real.UserID {
		t.Fatal("조직관리자가 해제했다")
	}
}

func Test95_273_GradeChangeClearsLink(t *testing.T) {
	l := setup273(t)
	vis := jwtCookieRole(t, model.RoleVisionAdmin)
	l.post(t, l.acct, "org", l.real.UserID, vis)
	if l.linked(t, l.acct) == "" {
		t.Fatal("연결 준비 실패")
	}
	l.post(t, l.acct, "none", l.real.UserID, vis) // 일반으로 낮춤 + 연결 값을 같이 보내도
	if l.linked(t, l.acct) != "" {
		t.Fatal("등급이 조직관리자가 아니면 연결값이 비워져야 한다")
	}
	// 일반 등급 계정에 직접 연결 시도
	l.post(t, l.general, "none", l.real.UserID, vis)
	if l.linked(t, l.general) != "" {
		t.Fatal("일반 계정에는 저장되지 않는다")
	}
}

func get273(t *testing.T, l *linked273, path string, ck *http.Cookie) string {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(ck)
	l.e.ServeHTTP(rec, req)
	return rec.Body.String()
}

func Test95_273_UsersPageShowsLinkOnlyToVision(t *testing.T) {
	l := setup273(t)
	vis := jwtCookieRole(t, model.RoleVisionAdmin)
	l.post(t, l.acct, "org", l.real.UserID, vis)
	body := get273(t, l, "/users", vis)
	if !strings.Contains(body, `data-linked-box`) || !strings.Contains(body, "실제 사용자: "+l.real.FullName) {
		t.Fatal("비전관리자 화면에 연결 상자·보조 표시가 있어야 한다")
	}
	if strings.Count(body, "data-linked-user") != 1 {
		t.Fatalf("보조 표시는 연결된 조직관리자 행에만: %d", strings.Count(body, "data-linked-user"))
	}
	// 연결 사용자를 비활성으로 만들면 경고
	l.real.IsActive = false
	if err := l.users.Update(l.real); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(get273(t, l, "/users", vis), "연결 사용자 비활성") {
		t.Fatal("비활성 경고가 없다")
	}
	// 조직관리자 화면에는 연결 상자가 없다.
	if strings.Contains(get273(t, l, "/users", jwtCookieUserClaims(t, l.admin2)), `data-linked-box`) {
		t.Fatal("비전관리자가 아니면 연결 상자가 보이면 안 된다")
	}
}
