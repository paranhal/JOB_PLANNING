package handler

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"customer-support/internal/model"
)

// 95-265: 대시보드 「팀 전체 · 지연」과 /?scope=team 은 조직 범위 안의 업무만 보여 준다.

func seedDelayed265(t *testing.T, wb interface {
	CreateTask(*model.WorkTask) error
}, title, assignee, org string) {
	t.Helper()
	if err := wb.CreateTask(&model.WorkTask{
		WorkType: model.WBWorkAdmin, Title: title, Status: model.WBTaskWaiting,
		Assignee: assignee, OrgID: org, DueDate: "2026-01-15", WorkDate: "2026-01-15", CustomerName: "시험기관",
	}); err != nil {
		t.Fatalf("%s: %v", title, err)
	}
}

func TestDashboardTeamDelayedNoForeignOrg265(t *testing.T) {
	e, users, wb := newAssigneeOrgServer(t)
	seedDelayed265(t, wb, "도서관지연업무ZZ", "도서관담당A", "O01")
	seedDelayed265(t, wb, "SI지연업무ZZ", "SI담당C", "O03")
	seedDelayed265(t, wb, "미디어지연업무ZZ", "미디어담당B", "O02")
	oa := mustUserByName(t, users, "oa01")
	for _, path := range []string{"/", "/?scope=team"} {
		rec := doGetWith(t, e, path, jwtCookieUser(t, oa))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, rec.Code)
		}
		body := rec.Body.String()
		if strings.Contains(body, "SI지연업무ZZ") || strings.Contains(body, "SI담당C") || strings.Contains(body, "미디어지연업무ZZ") || strings.Contains(body, "미디어담당B") {
			t.Fatalf("%s: 도서관 조직 화면에 타 조직 업무·담당자가 보인다", path)
		}
	}
	// 기본 화면의 팀 전체 카드에는 도서관 업무가 있다
	body := doGetWith(t, e, "/", jwtCookieUser(t, oa)).Body.String()
	if !strings.Contains(body, "팀 전체 · 지연") || !strings.Contains(body, "도서관지연업무ZZ") {
		t.Fatal("팀 전체 · 지연 카드에 도서관 업무가 없다")
	}
	// 팀 범위 화면 목록도 도서관 업무는 보인다
	if !strings.Contains(doGetWith(t, e, "/?scope=team", jwtCookieUser(t, oa)).Body.String(), "도서관지연업무ZZ") {
		t.Fatal("scope=team 에 도서관 업무가 없다")
	}
}

func TestDashboardTeamDelayedOrgSwitcher265(t *testing.T) {
	e, users, wb := newAssigneeOrgServer(t)
	seedDelayed265(t, wb, "도서관지연업무ZZ", "도서관담당A", "O01")
	seedDelayed265(t, wb, "SI지연업무ZZ", "SI담당C", "O03")
	vs := mustUserByName(t, users, "vs1")
	// 조직 전환 권한자가 SI 를 보면 SI 업무만 보인다
	body := doGetWith(t, e, "/?view_org_id=O03", jwtCookieViewOrg(t, vs, "O03")).Body.String()
	if !strings.Contains(body, "SI지연업무ZZ") || strings.Contains(body, "도서관지연업무ZZ") {
		t.Fatal("view_org_id=O03 화면이 SI 업무만 보여 주지 않는다")
	}
	// 전사 보기에서는 둘 다 보인다(기존 동작)
	all := doGetWith(t, e, "/?view_org_id=*", jwtCookieViewOrg(t, vs, "*")).Body.String()
	if !strings.Contains(all, "SI지연업무ZZ") || !strings.Contains(all, "도서관지연업무ZZ") {
		t.Fatal("전사 보기에서 업무가 빠졌다")
	}
}

func TestDashboardTeamDelayedBrowser265(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	e, users, wb := newAssigneeOrgServer(t)
	seedDelayed265(t, wb, "도서관지연업무ZZ", "도서관담당A", "O01")
	seedDelayed265(t, wb, "SI지연업무ZZ", "SI담당C", "O03")
	oa := mustUserByName(t, users, "oa01")
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-265"))
	_ = os.MkdirAll(shot, 0o755)
	cmd := exec.Command("node", "95_265_dashboard_team_org_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"LIB_COOKIE="+jwtCookieUser(t, oa).Value, "SCREENSHOT_DIR="+shot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}
