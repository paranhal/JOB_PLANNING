package handler

import (
	"customer-support/internal/appclock"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 95-262 #10·#12③: 새 업무 등록 모달 보호(드래그·Esc·닫기 확인·임시 보관·모달 안 오류).
func TestNewWorkModalGuard95_262(t *testing.T) {
	e, _, me, _, _ := seedPersonalBoard(t, "sqlite", filepath.Join(t.TempDir(), "nw262.db"))
	ck := jwtCookieVerified(t, me)
	// 마크업: 배경 닫기는 mousedown 기록을 쓰고, 닫기 경로는 한 곳(tryCloseNewWork)으로 모았다.
	body := doGetWith(t, e, "/workboard/board?view=sched&range=day&date="+appclock.Now().Format(dateLayout)+"&auto=0", ck).Body.String()
	for _, want := range []string{"nwOnEsc($event)", "nwBackdropDown", "tryCloseNewWork()", "data-nw-inline-error", "data-nw-draft-note", "/static/js/nw_modal_guard.js?v="} {
		if !strings.Contains(body, want) {
			t.Fatalf("모달에 %q 가 없다", want)
		}
	}
	if strings.Contains(body, `@click.self="closeNewWork()"`) {
		t.Fatal("배경 클릭이 아직 곧바로 닫는다")
	}

	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-262"))
	cmd := exec.Command("node", "95_262_modal_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"AUTH_COOKIE="+ck.Value, "SCREENSHOT_DIR="+shot)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v", err)
	}
}
