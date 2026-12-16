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
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
	"customer-support/internal/service/leavecalc"
	"customer-support/internal/service/leaveledger"
)

func mountLeave277(e *echo.Echo, h *Handler) {
	mountLeave161C(e, h)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.POST("/admin/leaves/correct", h.Leave.Correct)
	g.GET("/leaves", h.Leave.List)
}

func post277(t *testing.T, e *echo.Echo, u *model.User, path string, form url.Values) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	req.AddCookie(jwtCookieUserClaims(t, u))
	e.ServeHTTP(rec, req)
	return rec
}

func get277(t *testing.T, e *echo.Echo, u *model.User, path string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(jwtCookieUserClaims(t, u))
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s %d", path, rec.Code)
	}
	return rec.Body.String()
}

// 95-277: 신청 HTTP — 선택 없음 오류 / advance / absence 회귀.
func Test95_277_SubmitHTTPShortageModes(t *testing.T) {
	e, h, _, staff := new95_161LeaveApp(t)
	led := leaveledger.New(h.Leave.svc.DB)
	if err := led.Enable(staff.UserID, "O01", ""); err != nil {
		t.Fatal(err)
	}
	if err := led.AddOpening(staff.UserID, "2026-01-01", "2026-12-31", 480, "1"); err != nil {
		t.Fatal(err)
	}
	body := get277(t, e, staff, "/leaves/new")
	for _, w := range []string{`name="shortage_mode"`, "마이너스(선사용)", "결근 처리"} {
		if !strings.Contains(body, w) {
			t.Fatalf("form missing %q", w)
		}
	}
	form := url.Values{"type_key": {"annual"}, "period_mode": {"days"}, "start_date": {"2026-08-10"}, "end_date": {"2026-08-12"}, "reason": {"부족"}}
	rec := httptest.NewRecorder()
	do := func(f url.Values) *httptest.ResponseRecorder {
		rec = httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/leaves", strings.NewReader(f.Encode()))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
		req.AddCookie(jwtCookieUserClaims(t, staff))
		e.ServeHTTP(rec, req)
		return rec
	}
	if r := do(form); r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body.String(), "동의가 필요합니다") {
		t.Fatalf("선택 없음 %d", r.Code)
	}
	form.Set("shortage_mode", "advance")
	r := do(form)
	if r.Code != http.StatusSeeOther {
		t.Fatalf("advance %d %s", r.Code, r.Body.String())
	}
	var mode string
	var adv, abs int
	_ = h.Leave.svc.DB.QueryRow(`SELECT shortage_mode, advance_minutes, absence_minutes FROM leave_requests ORDER BY created_at DESC LIMIT 1`).Scan(&mode, &adv, &abs)
	if mode != "advance" || adv != 2*480 || abs != 0 {
		t.Fatalf("saved %s %d %d", mode, adv, abs)
	}
	// 결근 회귀(기존 체크박스 값으로도 동작)
	form.Del("shortage_mode")
	form.Set("absence_consent", "1")
	form.Set("start_date", "2026-09-07")
	form.Set("end_date", "2026-09-08")
	if r := do(form); r.Code != http.StatusSeeOther {
		t.Fatalf("absence %d", r.Code)
	}
}

// 승인 전 미리보기·내 휴가 화면의 음수 표시.
func Test95_277_NegativeRemainShownRed(t *testing.T) {
	e, h, _, staff := new95_161LeaveApp(t)
	mountLeave277(e, h)
	h.Leave.svc.Now = func() time.Time { return time.Date(2026, 8, 10, 9, 0, 0, 0, time.Local) }
	led := leaveledger.New(h.Leave.svc.DB)
	if err := led.Enable(staff.UserID, "O01", ""); err != nil {
		t.Fatal(err)
	}
	if err := led.AddOpening(staff.UserID, "2026-01-01", "2026-12-31", 480, "1"); err != nil {
		t.Fatal(err)
	}
	if err := led.RecordAdvance(nil, staff.UserID, "LR-X", "leave", "", 2*480, staff.UserID); err != nil {
		t.Fatal(err)
	}
	// 부여 1일 중 1일은 즉시 정산 → -1일
	body := get277(t, e, staff, "/leaves")
	if !strings.Contains(body, "-1일") || !strings.Contains(body, "text-danger") {
		t.Fatalf("내 휴가 음수 표시 없음")
	}
	body = get277(t, e, staff, "/leaves/new")
	if !strings.Contains(body, "-1일") {
		t.Fatal("신청 화면 음수 표시 없음")
	}
}

func setup277Admin(t *testing.T) (*echo.Echo, *Handler, *model.User, *model.User, *leaveledger.Service) {
	e, h, head, staff := new95_161LeaveApp(t)
	mountLeave277(e, h)
	h.Leave.svc.Now = func() time.Time { return time.Date(2026, 8, 10, 9, 0, 0, 0, time.Local) }
	led := leaveledger.New(h.Leave.svc.DB)
	led.Now = h.Leave.svc.Now
	if _, err := led.ApplyOpening([]leaveledger.OpeningInput{{UserID: staff.UserID, OrgID: "O01", GrantMin: 15 * 480, UsedMin: 3 * 480}}, 2026, map[string]string{staff.UserID: staff.FullName}); err != nil {
		t.Fatal(err)
	}
	return e, h, head, staff, led
}

func correctForm(uid, g, u, reason string) url.Values {
	return url.Values{"user_id": {uid}, "grant_days": {g}, "used_days": {u}, "reason": {reason}}
}

func loc277(rec *httptest.ResponseRecorder) string {
	l, _ := url.QueryUnescape(rec.Header().Get("Location"))
	return l
}

func Test95_277_AdminCorrectFlow(t *testing.T) {
	e, h, head, staff, led := setup277Admin(t)
	// 관리 화면에 수정 버튼과 패널
	body := get277(t, e, head, "/admin/leaves?user_id="+staff.UserID)
	for _, w := range []string{"data-correct-open", "data-correct-panel", `data-grant="15"`, `data-used="3"`, "부여·사용 수정 이력"} {
		if !strings.Contains(body, w) {
			t.Fatalf("admin page missing %q", w)
		}
	}
	// 사유 없음
	if r := post277(t, e, head, "/admin/leaves/correct", correctForm(staff.UserID, "20", "3", " ")); !strings.Contains(loc277(r), "err=사유") {
		t.Fatalf("사유 없음: %s", loc277(r))
	}
	// 0.5 단위 아님
	if r := post277(t, e, head, "/admin/leaves/correct", correctForm(staff.UserID, "20.3", "3", "x")); !strings.Contains(loc277(r), "err=") {
		t.Fatalf("0.5: %s", loc277(r))
	}
	// 부여만
	if r := post277(t, e, head, "/admin/leaves/correct", correctForm(staff.UserID, "20", "3", "부여만")); !strings.Contains(loc277(r), "ok=") || strings.Contains(loc277(r), "err=") {
		t.Fatalf("부여만: %s", loc277(r))
	}
	// 사용만
	if r := post277(t, e, head, "/admin/leaves/correct", correctForm(staff.UserID, "20", "5.5", "사용만")); strings.Contains(loc277(r), "err=") {
		t.Fatalf("사용만: %s", loc277(r))
	}
	// 둘 다
	if r := post277(t, e, head, "/admin/leaves/correct", correctForm(staff.UserID, "18", "6", "둘 다")); strings.Contains(loc277(r), "err=") {
		t.Fatalf("둘 다: %s", loc277(r))
	}
	b, _ := led.Balance(staff.UserID, "2026-08-10")
	if b.AvailableMinutes != 12*480 {
		t.Fatalf("remain %d", b.AvailableMinutes)
	}
	// 같은 값 → 이력 없음
	var before, after int
	_ = h.Leave.svc.DB.QueryRow(`SELECT COUNT(*) FROM leave_corrections`).Scan(&before)
	if r := post277(t, e, head, "/admin/leaves/correct", correctForm(staff.UserID, "18", "6", "같은 값")); !strings.Contains(loc277(r), "변경된 내용이 없") {
		t.Fatalf("same: %s", loc277(r))
	}
	_ = h.Leave.svc.DB.QueryRow(`SELECT COUNT(*) FROM leave_corrections`).Scan(&after)
	if before != 3 || after != 3 {
		t.Fatalf("history before=%d after=%d", before, after)
	}
	// 이력 화면(관리·내 연차)
	body = get277(t, e, head, "/admin/leaves?user_id="+staff.UserID)
	if !strings.Contains(body, "부여만") || !strings.Contains(body, "15일 → 20일") {
		t.Fatal("관리 이력")
	}
	body = get277(t, e, staff, "/leaves")
	if !strings.Contains(body, "data-my-corrections") || !strings.Contains(body, "둘 다") {
		t.Fatal("내 연차 이력")
	}
}

func Test95_277_AdminCorrectBelowConsumedRejected(t *testing.T) {
	e, h, head, staff, led := setup277Admin(t)
	if err := led.ConsumeApproved(h.Leave.svc.DB, staff.UserID, "LR-1", "2026-08-01", 2*480); err != nil {
		t.Fatal(err)
	}
	// 현재 사용 5일(초기 3 + 승인 2). 승인분 2일보다 작게 → 거부, 최소값 안내
	r := post277(t, e, head, "/admin/leaves/correct", correctForm(staff.UserID, "15", "1", "너무 작게"))
	if !strings.Contains(loc277(r), "err=") || !strings.Contains(loc277(r), "최소 2일") {
		t.Fatalf("below consumed: %s", loc277(r))
	}
	st, _ := led.CorrectionStateOf(staff.UserID)
	if st.UsedMin != 5*480 {
		t.Fatalf("거부됐는데 값이 바뀜 %d", st.UsedMin)
	}
	// 부여를 사용(5일)보다 작게
	r = post277(t, e, head, "/admin/leaves/correct", correctForm(staff.UserID, "1", "5", "부여 작게"))
	if !strings.Contains(loc277(r), "err=") {
		t.Fatalf("grant below used: %s", loc277(r))
	}
	// 승인분 위에서는 허용(사용 2일까지 낮춤)
	r = post277(t, e, head, "/admin/leaves/correct", correctForm(staff.UserID, "15", "2", "정정"))
	if strings.Contains(loc277(r), "err=") {
		t.Fatalf("allowed: %s", loc277(r))
	}
}

func Test95_277_AdminCorrectScopeAndPermission(t *testing.T) {
	e, h, head, staff, _ := setup277Admin(t)
	// 일반 직원은 403
	if r := post277(t, e, staff, "/admin/leaves/correct", correctForm(staff.UserID, "20", "3", "x")); r.Code != http.StatusForbidden {
		t.Fatalf("staff %d", r.Code)
	}
	// 읽기 전용 관리자는 403
	ro := &model.User{Username: "ro277", PasswordHash: HashPassword("pw"), FullName: "읽기관리", Role: model.RoleOrgAdmin, IsActive: true, IsReadOnly: true, OrgID: "O01", ProfileDone: true}
	if err := repository.NewUserRepo(h.Leave.svc.DB).Create(ro); err != nil {
		t.Fatal(err)
	}
	if r := post277(t, e, ro, "/admin/leaves/correct", correctForm(staff.UserID, "20", "3", "x")); r.Code != http.StatusForbidden {
		t.Fatalf("readonly %d", r.Code)
	}
	// 범위 밖(다른 조직) 직원은 403
	other := &model.User{Username: "other277", PasswordHash: HashPassword("pw"), FullName: "타조직", Role: model.RoleTech, IsActive: true, OrgID: "O02", ProfileDone: true}
	if err := repository.NewUserRepo(h.Leave.svc.DB).Create(other); err != nil {
		t.Skipf("타 조직 사용자를 만들 수 없음: %v", err)
	}
	if r := post277(t, e, head, "/admin/leaves/correct", correctForm(other.UserID, "20", "3", "x")); r.Code != http.StatusForbidden {
		t.Fatalf("out of scope %d", r.Code)
	}
}

func Test95_277_AdminAdjustBeyondBalanceBecomesAdvance(t *testing.T) {
	e, h, head, staff, led := setup277Admin(t)
	// 잔여 12일에서 14일 차감 → 오류 대신 초과 2일은 선사용
	form := url.Values{"user_id": {staff.UserID}, "days": {"-14"}, "note": {"과다 사용 정정"}}
	r := post277(t, e, head, "/admin/leaves/adjust", form)
	if strings.Contains(loc277(r), "err=") {
		t.Fatalf("adjust err: %s", loc277(r))
	}
	b, _ := led.Balance(staff.UserID, "2026-08-10")
	if b.AvailableMinutes != -2*480 {
		t.Fatalf("remain %d", b.AvailableMinutes)
	}
	// 사유 없으면 오류
	form.Set("note", "")
	if r := post277(t, e, head, "/admin/leaves/adjust", form); !strings.Contains(loc277(r), "err=") {
		t.Fatal("사유 없이 통과")
	}
	body := get277(t, e, head, "/admin/leaves")
	if !strings.Contains(body, "-2일") || !strings.Contains(body, "text-danger") {
		t.Fatal("관리 화면 음수 표시")
	}
	_ = h
	_ = leavecalc.TypeAnnual
}

func Test95_277_TeamAndOpeningShowNegative(t *testing.T) {
	e, h, head, staff, led := setup277Admin(t)
	if err := led.RecordAdvance(nil, staff.UserID, "LR-N", "leave", "", 14*480, staff.UserID); err != nil {
		t.Fatal(err)
	}
	if body := get277(t, e, head, "/leaves/team"); !strings.Contains(body, "-2일") {
		t.Fatal("팀 휴가 음수 표시")
	}
	_ = h
}

// 95-279: 사용 > 부여 수정, 영문 오류 금지, 권한.
func Test95_279_HTTPCorrectUsedOverGrant(t *testing.T) {
	e, h, head, staff, led := setup277Admin(t)
	// 초기: 부여 15 / 사용 3. 부여 16 / 사용 18 → 선사용 2일
	r := post277(t, e, head, "/admin/leaves/correct", correctForm(staff.UserID, "16", "18", "사용 정정"))
	l := loc277(r)
	if r.Code != http.StatusSeeOther || strings.Contains(l, "err=") || !strings.Contains(l, "ok=") || !strings.Contains(l, "-2일") {
		t.Fatalf("correct: %d %s", r.Code, l)
	}
	b, _ := led.Balance(staff.UserID, "2026-08-10")
	if b.AvailableMinutes != -2*480 {
		t.Fatalf("remain %d", b.AvailableMinutes)
	}
	body := get277(t, e, head, "/admin/leaves?user_id="+staff.UserID)
	for _, w := range []string{"-2일", "text-danger", "선사용 2일 포함", "data-correct-minus-banner", "마이너스(선사용)"} {
		if !strings.Contains(body, w) {
			t.Fatalf("관리 화면 누락 %q", w)
		}
	}
	// 어떤 수정 오류도 영문 insufficient 를 내지 않는다
	for _, f := range []url.Values{
		correctForm(staff.UserID, "1", "40", "큰 값"),
		correctForm(staff.UserID, "16", "0", "작게"),
		correctForm(staff.UserID, "-1", "3", "음수"),
		correctForm(staff.UserID, "x", "3", "문자"),
	} {
		l := strings.ToLower(loc277(post277(t, e, head, "/admin/leaves/correct", f)))
		if strings.Contains(l, "insufficient") || strings.Contains(l, "balance") {
			t.Fatalf("영문 오류 노출: %s", l)
		}
	}
	// 권한(403)
	if r := post277(t, e, staff, "/admin/leaves/correct", correctForm(staff.UserID, "16", "18", "x")); r.Code != http.StatusForbidden {
		t.Fatalf("staff %d", r.Code)
	}
	_ = h
}

func Test95_279_Browser(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	e, h, head, staff, _ := setup277Admin(t)
	// 세션 갱신 시 프로필 미완료로 되돌아가지 않도록 DB 의 사용자도 프로필 완료로 둔다.
	if _, err := h.Leave.svc.DB.Exec(`UPDATE users SET profile_done=1, mobile='010-0000-0000', email='t279@example.test' WHERE user_id IN (?,?)`, head.UserID, staff.UserID); err != nil {
		t.Fatal(err)
	}
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	cmd := exec.Command("node", "95_279_leave_minus_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"HEAD_COOKIE="+jwtCookieUserClaims(t, head).Value, "STAFF_ID="+staff.UserID)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") || strings.Contains(s, "playwright") && strings.Contains(s, "install") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}
