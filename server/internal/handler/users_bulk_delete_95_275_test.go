package handler

import (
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

// 95-275: 사용자 관리 선택 줄 「삭제」(일괄 소프트 삭제). 비젼관리자 전용.
type bulk275 struct {
	e     *echo.Echo
	users *repository.UserRepo
	vis   *model.User
	a, b  *model.User // 삭제 대상 일반 계정
	busy  *model.User // 담당 업무가 있는 계정
	org   *model.User // 조직관리자
}

func setup275(t *testing.T) (*bulk275, *echo.Echo) {
	t.Helper()
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "b275.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	users := repository.NewUserRepo(db)
	settings := repository.NewSettingsRepo(db)
	_ = settings.Set(repository.SettingVisionAdminPassword, HashPassword("vision-lock1"))
	mk := func(name, role, org string) *model.User {
		u := &model.User{Username: name, PasswordHash: HashPassword("password10"), FullName: name + "이름", Role: role, IsActive: true, OrgID: org, ProfileDone: true}
		if err := users.Create(u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	b := &bulk275{users: users,
		vis:  mk("vis275", model.RoleVisionAdmin, ""),
		a:    mk("del275a", model.RoleTech, "O01"),
		b:    mk("del275b", model.RoleSales, "O01"),
		busy: mk("busy275", model.RoleTech, "O01"),
		org:  mk("org275", model.RoleOrgAdmin, "O01"),
	}
	if _, err := db.Exec(`INSERT INTO work_task_members (task_id, assignee, user_id, member_role, sort_order) VALUES ('WT-275','담당',?,'owner',0)`, b.busy.UserID); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	e.Renderer = NewRenderer()
	h := New(db)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.GET("/users", h.Auth.UserList)
	g.POST("/users/bulk/delete", h.Auth.UsersBulkDelete)
	g.POST("/users/:id/update", h.Auth.UserUpdate)
	g.GET("/admin/users/deleted", h.Auth.DeletedUsers)
	b.e = e
	return b, e
}

func (b *bulk275) post(t *testing.T, ck *http.Cookie, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/users/bulk/delete", strings.NewReader(form.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	req.AddCookie(ck)
	b.e.ServeHTTP(rec, req)
	return rec
}

func (b *bulk275) get(t *testing.T, path string, ck *http.Cookie) string {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(ck)
	b.e.ServeHTTP(rec, req)
	return rec.Body.String()
}

func (b *bulk275) deleted(t *testing.T, u *model.User) bool {
	t.Helper()
	got, err := b.users.GetByID(u.UserID)
	if err != nil || got == nil {
		t.Fatal(err)
	}
	return got.IsDeleted()
}

func form275(pw, reason string, ids ...string) url.Values {
	f := url.Values{"vision_password": {pw}, "reason": {reason}}
	for _, id := range ids {
		f.Add("user_ids", id)
	}
	return f
}

func loc275(rec *httptest.ResponseRecorder) string {
	l, _ := url.QueryUnescape(rec.Header().Get("Location"))
	return l
}

func Test95_275_DeletesAndAudits(t *testing.T) {
	b, _ := setup275(t)
	vis := jwtCookieVerified(t, b.vis)
	rec := b.post(t, vis, form275("vision-lock1", "퇴사 정리", b.a.UserID, b.b.UserID))
	if !strings.Contains(loc275(rec), "ok=deleted") || !strings.Contains(loc275(rec), "n=2") {
		t.Fatalf("결과 %d %s", rec.Code, loc275(rec))
	}
	if !b.deleted(t, b.a) || !b.deleted(t, b.b) {
		t.Fatal("삭제되지 않았다")
	}
	if b.deleted(t, b.org) {
		t.Fatal("선택하지 않은 계정이 지워졌다")
	}
	if !strings.Contains(b.get(t, "/admin/users/deleted", vis), b.a.FullName) {
		t.Fatal("삭제 내역에 없다")
	}
	// 삭제 사유·처리자는 계정 행에 남는다(접근 로그는 쓰기 전용이라 테스트에서 읽지 않는다).
	for _, u := range []*model.User{b.a, b.b} {
		got, _ := b.users.GetByID(u.UserID)
		if got.DeleteReason != "퇴사 정리" || got.DeletedBy != b.vis.UserID {
			t.Fatalf("삭제 사유·처리자 %+v", got)
		}
	}
	if !strings.Contains(b.get(t, "/users?ok=deleted&n=2", vis), "2명 삭제했습니다.") {
		t.Fatal("완료 안내 없음")
	}
}

func Test95_275_ForbiddenForNonVision(t *testing.T) {
	b, _ := setup275(t)
	for name, ck := range map[string]*http.Cookie{
		"조직관리자": jwtCookieUserClaims(t, b.org), "일반": jwtCookieUserClaims(t, b.a),
	} {
		rec := b.post(t, ck, form275("vision-lock1", "사유", b.b.UserID))
		if rec.Code == http.StatusSeeOther && strings.Contains(loc275(rec), "ok=deleted") {
			t.Errorf("%s: 삭제가 통과됐다", name)
		}
		if b.deleted(t, b.b) {
			t.Fatalf("%s: 계정이 지워졌다", name)
		}
	}
	ro := jwtCookieReadOnly(t, model.RoleVisionAdmin)
	b.post(t, ro, form275("vision-lock1", "사유", b.b.UserID))
	if b.deleted(t, b.b) {
		t.Fatal("읽기전용 세션이 삭제했다")
	}
}

func Test95_275_BadPasswordOrReasonDeletesNothing(t *testing.T) {
	b, _ := setup275(t)
	vis := jwtCookieVerified(t, b.vis)
	for name, f := range map[string]url.Values{
		"비밀번호 틀림": form275("wrong", "사유", b.a.UserID, b.b.UserID),
		"비밀번호 빈값": form275("", "사유", b.a.UserID),
		"사유 빈값":   form275("vision-lock1", "  ", b.a.UserID, b.b.UserID),
	} {
		rec := b.post(t, vis, f)
		if !strings.Contains(loc275(rec), "err=") {
			t.Errorf("%s: 오류 안내가 필요 %s", name, loc275(rec))
		}
		if b.deleted(t, b.a) || b.deleted(t, b.b) {
			t.Fatalf("%s: 삭제되면 안 된다", name)
		}
	}
}

func Test95_275_ExcludesSelfAndSkipsAssigned(t *testing.T) {
	b, _ := setup275(t)
	vis := jwtCookieVerified(t, b.vis)
	// 본인만 고르면 삭제 0명
	rec := b.post(t, vis, form275("vision-lock1", "사유", b.vis.UserID))
	if !strings.Contains(loc275(rec), "err=") || b.deleted(t, b.vis) {
		t.Fatalf("본인은 제외돼야 한다 %s", loc275(rec))
	}
	// 담당 업무 있는 계정은 건너뛰고 나머지는 삭제
	rec = b.post(t, vis, form275("vision-lock1", "정리", b.vis.UserID, b.a.UserID, b.busy.UserID))
	l := loc275(rec)
	if !strings.Contains(l, "n=1") || !strings.Contains(l, b.busy.FullName+"(업무 1건)") {
		t.Fatalf("건너뜀 안내 %s", l)
	}
	if !b.deleted(t, b.a) || b.deleted(t, b.busy) || b.deleted(t, b.vis) {
		t.Fatal("삭제 대상이 잘못됐다")
	}
	body := b.get(t, rec.Header().Get("Location"), vis)
	if !strings.Contains(body, "1명 삭제, 1명은 담당 업무가 있어 건너뜀") || !strings.Contains(body, b.busy.FullName+"(업무 1건)") {
		t.Fatal("화면 안내 문구")
	}
	// 전부 건너뛰면 삭제 0명 → 오류
	rec = b.post(t, vis, form275("vision-lock1", "정리", b.busy.UserID))
	if !strings.Contains(loc275(rec), "err=") || !strings.Contains(loc275(rec), "삭제된 계정이 없습니다") {
		t.Fatalf("삭제 0명 %s", loc275(rec))
	}
}

func Test95_275_EmptySelection(t *testing.T) {
	b, _ := setup275(t)
	rec := b.post(t, jwtCookieVerified(t, b.vis), form275("vision-lock1", "사유"))
	if !strings.Contains(loc275(rec), "err=") {
		t.Fatalf("선택 0명 %s", loc275(rec))
	}
}

func Test95_275_TemplateButtonVisionOnlyAndOrder(t *testing.T) {
	b, _ := setup275(t)
	vis := b.get(t, "/users", jwtCookieVerified(t, b.vis))
	i, j := strings.Index(vis, `id="bulk-delete"`), strings.Index(vis, `id="bulk-clear"`)
	if i < 0 || j < 0 || i > j {
		t.Fatalf("삭제 버튼이 선택 해제 앞에 있어야 한다 %d %d", i, j)
	}
	if !strings.Contains(vis, `data-bulk-delete-panel`) || !strings.Contains(vis, `action="/users/bulk/delete"`) {
		t.Fatal("확인 패널 없음")
	}
	org := b.get(t, "/users", jwtCookieVerified(t, b.org))
	if strings.Contains(org, `id="bulk-delete"`) || strings.Contains(org, "data-bulk-delete-panel") {
		t.Fatal("조직관리자에게 삭제 버튼이 보인다")
	}
	if !strings.Contains(org, `id="bulk-clear"`) {
		t.Fatal("조직관리자의 선택 해제가 사라졌다")
	}
}

func Test95_275_BrowserFlow(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	b, e := setup275(t)
	staticDir, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-275"))
	_ = os.MkdirAll(shot, 0o755)
	cmd := exec.Command("node", "95_275_bulk_delete_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"VISION_COOKIE="+jwtCookieVerified(t, b.vis).Value, "SCREENSHOT_DIR="+shot,
		"USERS="+b.a.Username+","+b.b.Username, "PW=vision-lock1")
	if out, err := cmd.CombinedOutput(); err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "브라우저 실행 실패") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
	if !b.deleted(t, b.a) || !b.deleted(t, b.b) {
		t.Fatal("브라우저로 확정했는데 삭제되지 않았다")
	}
}
