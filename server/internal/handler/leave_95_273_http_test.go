package handler

import (
	"os"
	"os/exec"
	"path/filepath"

	"customer-support/internal/service/approval"
	"customer-support/internal/service/leaveapp"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-273: 연결된 실제 사용자 이름이 화면(/leaves, /approvals)·HWPX 승인란에 나오고, 해제하면 이전 동작으로 돌아온다.
func Test95_273_ScreensShowLinkedUser(t *testing.T) {
	e, h, head, staff := new95_160LeaveApp(t)
	users := repository.NewUserRepo(h.Leave.svc.DB)
	real := &model.User{Username: "r273", PasswordHash: HashPassword("pw"), FullName: "홍길동", Role: model.RoleTech, IsActive: true, OrgID: "O01", ProfileDone: true}
	if err := users.Create(real); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Leave.svc.DB.Exec(`UPDATE users SET linked_user_id=? WHERE user_id=?`, real.UserID, head.UserID); err != nil {
		t.Fatal(err)
	}
	do := func(method, path string, u *model.User, form url.Values) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
		req.AddCookie(jwtCookieUserClaims(t, u))
		e.ServeHTTP(rec, req)
		return rec
	}
	rec := do(http.MethodPost, "/leaves", staff, url.Values{
		"type_key": {"annual"}, "period_mode": {"days"}, "start_date": {"2026-11-20"}, "end_date": {"2026-11-20"}, "reason": {"273"},
	})
	leavePath := strings.Split(rec.Header().Get("Location"), "?")[0]
	var arID string
	_ = h.Leave.svc.DB.QueryRow(`SELECT request_id FROM approval_requests WHERE doc_type='leave' ORDER BY submitted_at DESC LIMIT 1`).Scan(&arID)
	if rec := do(http.MethodPost, "/approvals/"+arID+"/approve", head, url.Values{}); rec.Code != http.StatusSeeOther {
		t.Fatalf("approve %d", rec.Code)
	}
	for _, p := range []string{leavePath, "/approvals/" + arID} {
		u := staff
		if strings.HasPrefix(p, "/approvals") {
			u = head
		}
		body := do(http.MethodGet, p, u, url.Values{}).Body.String()
		if !strings.Contains(body, "홍길동") || !strings.Contains(body, "연결 사용자 표시") {
			t.Fatalf("%s: 연결 사용자가 승인란에 나와야 한다", p)
		}
	}
	// 승인 이력 처리자는 계정 그대로
	var by string
	_ = h.Leave.svc.DB.QueryRow(`SELECT COALESCE(acted_by,'') FROM approval_steps WHERE request_id=? AND status='approved'`, arID).Scan(&by)
	if by != head.UserID {
		t.Fatalf("acted_by=%q", by)
	}
	if rec := do(http.MethodGet, leavePath+"/hwpx", staff, url.Values{}); rec.Code != http.StatusOK || rec.Body.Len() < 100 {
		t.Fatalf("hwpx %d", rec.Code)
	}
	// 연결 해제 → 이전 동작
	_, _ = h.Leave.svc.DB.Exec(`UPDATE users SET linked_user_id='' WHERE user_id=?`, head.UserID)
	body := do(http.MethodGet, leavePath, staff, url.Values{}).Body.String()
	if strings.Contains(body, "홍길동") || strings.Contains(body, "연결 사용자 표시") || !strings.Contains(body, "팀장") {
		t.Fatal("해제 후에는 계정 이름이 나와야 한다")
	}
}

func Test95_273_BrowserScreens(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	e, h, head, staff := new95_160LeaveApp(t)
	users := repository.NewUserRepo(h.Leave.svc.DB)
	real := &model.User{Username: "r273b", PasswordHash: HashPassword("pw"), FullName: "홍길동", Role: model.RoleTech, IsActive: true, OrgID: "O01", ProfileDone: true}
	vis := &model.User{Username: "v273", PasswordHash: HashPassword("pw"), FullName: "비전관리", Role: model.RoleVisionAdmin, IsActive: true, ProfileDone: true}
	for _, u := range []*model.User{real, vis} {
		if err := users.Create(u); err != nil {
			t.Fatal(err)
		}
	}
	sa := approval.Actor{UserID: staff.UserID, OrgID: "O01", Role: model.RoleTech, Name: "직원"}
	id, err := h.Leave.svc.Submit(sa, leaveapp.Input{TypeKey: "annual", PeriodMode: "days", StartDate: "2026-12-21", EndDate: "2026-12-21", Reason: "273"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Leave.eng.Approve(approval.Actor{UserID: head.UserID, OrgID: "O01", Role: model.RoleOrgAdmin, Name: "팀장"}, arOf272(t, h, id), "", ""); err != nil {
		t.Fatal(err)
	}
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.GET("/users", h.Auth.UserList)
	g.POST("/users/:id/update", h.Auth.UserUpdate)
	staticDir, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-273"))
	_ = os.MkdirAll(shot, 0o755)
	cmd := exec.Command("node", "95_273_linked_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"VISION_COOKIE="+jwtCookieVerified(t, vis).Value, "SCREENSHOT_DIR="+shot,
		"DOC_PATH=/leaves/"+id, "ACCT_NAME="+head.FullName, "REAL_NAME="+real.FullName)
	if out, err := cmd.CombinedOutput(); err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "브라우저 실행 실패") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}
