package handler

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"customer-support/internal/model"
)

// 95-276: 사용자 관리 수정 패널 너비 조절.
func Test95_276_UsersPageRendersResizableDrawer(t *testing.T) {
	b, _ := setup275(t)
	body := b.get(t, "/users", jwtCookieVerified(t, b.vis))
	for _, want := range []string{
		`id="drawer-resize"`, `role="separator"`, `tabindex="0"`, `var(--drawer-w, 430px)`,
		`data-drawer-w="360"`, `data-drawer-w="430"`, `data-drawer-w="720"`, `좁게`, `기본`, `넓게`,
		`users.drawerW`, `id="edit-form"`, `id="dClose"`, `id="dSigPad"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("렌더 결과에 %q 가 없다", want)
		}
	}
	if strings.Contains(body, "w-[430px]") {
		t.Error("고정 w-[430px] 가 남아 있다")
	}
	// 핸들은 sm(640px) 미만에서 숨김
	if !strings.Contains(body, `hidden sm:block`) || !strings.Contains(body, `hidden sm:inline-flex`) {
		t.Error("모바일에서 핸들·버튼을 숨기는 클래스가 없다")
	}
	// 기존 서랍 구조 유지
	if !strings.Contains(body, "min-h-full shrink-0") {
		t.Error("edit-form shrink-0 이 사라졌다")
	}
}

func Test95_276_BrowserDrawerResize(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	b, e := setup275(t)
	staticDir, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-276"))
	_ = os.MkdirAll(shot, 0o755)
	cmd := exec.Command("node", "95_276_drawer_resize_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"VISION_COOKIE="+jwtCookieVerified(t, b.vis).Value, "SCREENSHOT_DIR="+shot, "USER_NAME="+b.a.FullName)
	if out, err := cmd.CombinedOutput(); err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "브라우저 실행 실패") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
	_ = model.RoleVisionAdmin
}
