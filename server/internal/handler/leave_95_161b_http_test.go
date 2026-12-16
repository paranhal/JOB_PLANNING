package handler

import (
	"encoding/json"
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
	"customer-support/internal/service/approval"
	"customer-support/internal/service/leaveapp"
	"customer-support/internal/service/leaveledger"
)

func new95_161LeaveApp(t *testing.T) (*echo.Echo, *Handler, *model.User, *model.User) {
	t.Helper()
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "leave161b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	users := repository.NewUserRepo(db)
	head := &model.User{Username: "admin", PasswordHash: HashPassword("pw"), FullName: "팀장", Role: model.RoleOrgAdmin, IsActive: true, OrgID: "O01", ProfileDone: true}
	staff := &model.User{Username: "s161b", PasswordHash: HashPassword("pw"), FullName: "직원", Role: model.RoleTech, IsActive: true, OrgID: "O01", ProfileDone: true}
	for _, u := range []*model.User{head, staff} {
		if err := users.Create(u); err != nil {
			t.Fatal(err)
		}
	}
	h := New(db)
	_, _ = db.Exec(`UPDATE orgs SET admin_login_prefix='' WHERE org_id='O01'`)
	if err := h.Leave.eng.SetOrgHead(approval.Actor{UserID: head.UserID, OrgID: "O01", Role: model.RoleOrgAdmin}, head.UserID, "O01"); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	e.Renderer = NewRenderer()
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.GET("/leaves", h.Leave.List)
	g.GET("/leaves/new", h.Leave.New)
	g.GET("/leaves/preview", h.Leave.Preview)
	g.POST("/leaves", h.Leave.Create)
	g.GET("/leaves/approved", h.Leave.ApprovedBox)
	g.GET("/leaves/approved/backfill", h.Leave.BackfillPreview)
	g.POST("/leaves/approved/backfill", h.Leave.BackfillApply)
	g.POST("/leaves/:id/docs/regenerate", h.Leave.DocRegenerate)
	g.GET("/leaves/:id/hwpx", h.Leave.Download)
	g.GET("/leaves/:id", h.Leave.Show)
	g.POST("/leaves/:id/cancel", h.Leave.Cancel)
	g.POST("/leaves/:id/admin-cancel", h.Leave.AdminCancel)
	g.POST("/leaves/:id/cancel/withdraw", h.Leave.CancelWithdraw)
	g.POST("/approvals/:id/reject", h.Leave.Reject)
	g.GET("/approvals/inbox", h.Leave.Inbox)
	g.GET("/approvals/:id", h.Leave.ApprovalShow)
	g.POST("/approvals/:id/approve", h.Leave.Approve)
	return e, h, head, staff
}

func Test95_161B_ListUnregisteredDash(t *testing.T) {
	e, _, _, staff := new95_161LeaveApp(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/leaves", nil)
	req.AddCookie(jwtCookieUserClaims(t, staff))
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "— (기초 잔액 등록 필요)") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func Test95_161B_FormRemainAndPreviewShortage(t *testing.T) {
	e, h, _, staff := new95_161LeaveApp(t)
	led := leaveledger.New(h.Leave.svc.DB)
	if err := led.Enable(staff.UserID, "O01", ""); err != nil {
		t.Fatal(err)
	}
	if err := led.AddOpening(staff.UserID, "2026-01-01", "2026-12-31", 480, "1"); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/leaves/new", nil)
	req.AddCookie(jwtCookieUserClaims(t, staff))
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "1일") {
		t.Fatalf("form remain %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `name="shortage_mode"`) {
		t.Fatal("shortage_mode field(95-277: 결근 동의 체크박스 → 마이너스/결근 선택)")
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/leaves/preview?type_key=annual&period_mode=days&start_date=2026-08-10&end_date=2026-08-14", nil)
	req.AddCookie(jwtCookieUserClaims(t, staff))
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview %d", rec.Code)
	}
	var pv leaveapp.Preview
	if err := json.Unmarshal(rec.Body.Bytes(), &pv); err != nil {
		t.Fatal(err)
	}
	if !pv.Shortage || !strings.Contains(pv.Message, "결근 처리") {
		t.Fatalf("%+v", pv)
	}
	form := url.Values{
		"type_key": {"annual"}, "period_mode": {"days"},
		"start_date": {"2026-08-10"}, "end_date": {"2026-08-14"}, "reason": {"부족테스트"},
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/leaves", strings.NewReader(form.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	req.AddCookie(jwtCookieUserClaims(t, staff))
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("no consent %d loc=%s", rec.Code, rec.Header().Get("Location"))
	}
	if !strings.Contains(rec.Body.String(), "동의가 필요합니다") || !strings.Contains(rec.Body.String(), "2026-08-10") {
		t.Fatalf("동의 오류 입력 유지 %s", rec.Body.String())
	}
	form.Set("absence_consent", "1")
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/leaves", strings.NewReader(form.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	req.AddCookie(jwtCookieUserClaims(t, staff))
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(strings.Split(rec.Header().Get("Location"), "?")[0], "/leaves/LR-") {
		t.Fatalf("with consent %s", rec.Header().Get("Location"))
	}
}

func Test95_161B_ApproveReducesThenCancelRestores(t *testing.T) {
	e, h, head, staff := new95_161LeaveApp(t)
	led := leaveledger.New(h.Leave.svc.DB)
	if err := led.Enable(staff.UserID, "O01", "2026-01-01"); err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"type_key": {"annual"}, "period_mode": {"days"},
		"start_date": {"2026-08-10"}, "end_date": {"2026-08-10"}, "reason": {"잔여감소"},
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/leaves", strings.NewReader(form.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	req.AddCookie(jwtCookieUserClaims(t, staff))
	e.ServeHTTP(rec, req)
	leavePath := strings.Split(rec.Header().Get("Location"), "?")[0]
	leaveID := strings.TrimPrefix(leavePath, "/leaves/")
	var arID string
	_ = h.Leave.svc.DB.QueryRow(`SELECT approval_request_id FROM leave_requests WHERE leave_req_id=?`, leaveID).Scan(&arID)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/approvals/"+arID+"/approve", strings.NewReader(""))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	req.AddCookie(jwtCookieUserClaims(t, head))
	e.ServeHTTP(rec, req)
	sn, err := led.Snapshot(staff.UserID, "2026-08-10")
	if err != nil || sn.Balance.AvailableMinutes != 14*480 {
		t.Fatalf("after approve %+v err=%v", sn, err)
	}
	h.Leave.svc.Now = func() time.Time { return time.Date(2026, 8, 7, 10, 0, 0, 0, time.Local) }
	post := func(path string, ck *http.Cookie, v url.Values) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		rq := httptest.NewRequest(http.MethodPost, path, strings.NewReader(v.Encode()))
		rq.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
		rq.AddCookie(ck)
		e.ServeHTTP(rr, rq)
		return rr
	}
	avail := func() int {
		sn, err := led.Snapshot(staff.UserID, "2026-08-10")
		if err != nil {
			t.Fatal(err)
		}
		return sn.Balance.AvailableMinutes
	}
	// 사유 없이는 취소 신청 불가
	if rr := post("/leaves/"+leaveID+"/cancel", jwtCookieUserClaims(t, staff), url.Values{}); rr.Code != http.StatusSeeOther || !strings.Contains(rr.Header().Get("Location"), "err=") {
		t.Fatalf("사유 없는 취소 %d %s", rr.Code, rr.Header().Get("Location"))
	}
	// 취소 신청 → 결재 대기: 차감은 그대로
	if rr := post("/leaves/"+leaveID+"/cancel", jwtCookieUserClaims(t, staff), url.Values{"cancel_reason": {"일정 변경"}}); rr.Code != http.StatusSeeOther || strings.Contains(rr.Header().Get("Location"), "err=") {
		t.Fatalf("취소 신청 %d %s", rr.Code, rr.Header().Get("Location"))
	}
	if avail() != 14*480 {
		t.Fatalf("취소 승인 전에는 차감이 유지돼야 한다 %d", avail())
	}
	var cancelAR, st string
	_ = h.Leave.svc.DB.QueryRow(`SELECT COALESCE(cancel_request_id,''), status FROM leave_requests WHERE leave_req_id=?`, leaveID).Scan(&cancelAR, &st)
	if cancelAR == "" || st != "approved" {
		t.Fatalf("취소 대기 표시 %q %s", cancelAR, st)
	}
	for path, want := range map[string]string{"/leaves/" + leaveID: "data-leave-cancel-pending", "/approvals/" + cancelAR: "data-leave-cancel-request"} {
		ck := jwtCookieUserClaims(t, staff)
		if strings.HasPrefix(path, "/approvals/") {
			ck = jwtCookieUserClaims(t, head)
		}
		rr := httptest.NewRecorder()
		rq := httptest.NewRequest(http.MethodGet, path, nil)
		rq.AddCookie(ck)
		e.ServeHTTP(rr, rq)
		if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), want) {
			t.Fatalf("%s %d 에 %s 없음", path, rr.Code, want)
		}
	}
	// 중복 취소 신청 불가
	if rr := post("/leaves/"+leaveID+"/cancel", jwtCookieUserClaims(t, staff), url.Values{"cancel_reason": {"또"}}); !strings.Contains(rr.Header().Get("Location"), "err=") {
		t.Fatal("취소 결재 중에 다시 신청됐다")
	}
	// 반려 → 원 문서 유지, 차감 유지, 다시 신청 가능
	if rr := post("/approvals/"+cancelAR+"/reject", jwtCookieUserClaims(t, head), url.Values{"comment": {"불가"}}); rr.Code != http.StatusSeeOther {
		t.Fatalf("반려 %d", rr.Code)
	}
	_ = h.Leave.svc.DB.QueryRow(`SELECT COALESCE(cancel_request_id,''), status FROM leave_requests WHERE leave_req_id=?`, leaveID).Scan(&cancelAR, &st)
	if cancelAR != "" || st != "approved" || avail() != 14*480 {
		t.Fatalf("반려 후 %q %s %d", cancelAR, st, avail())
	}
	// 다시 신청 → 회수 → 원 문서 유지
	post("/leaves/"+leaveID+"/cancel", jwtCookieUserClaims(t, staff), url.Values{"cancel_reason": {"재신청"}})
	if rr := post("/leaves/"+leaveID+"/cancel/withdraw", jwtCookieUserClaims(t, staff), url.Values{}); strings.Contains(rr.Header().Get("Location"), "err=") {
		t.Fatalf("회수 %s", rr.Header().Get("Location"))
	}
	_ = h.Leave.svc.DB.QueryRow(`SELECT COALESCE(cancel_request_id,''), status FROM leave_requests WHERE leave_req_id=?`, leaveID).Scan(&cancelAR, &st)
	if cancelAR != "" || st != "approved" || avail() != 14*480 {
		t.Fatalf("회수 후 %q %s", cancelAR, st)
	}
	// 다시 신청 → 승인 → 복원
	post("/leaves/"+leaveID+"/cancel", jwtCookieUserClaims(t, staff), url.Values{"cancel_reason": {"최종 취소"}})
	_ = h.Leave.svc.DB.QueryRow(`SELECT COALESCE(cancel_request_id,'') FROM leave_requests WHERE leave_req_id=?`, leaveID).Scan(&cancelAR)
	if rr := post("/approvals/"+cancelAR+"/approve", jwtCookieUserClaims(t, head), url.Values{}); rr.Code != http.StatusSeeOther {
		t.Fatalf("취소 승인 %d", rr.Code)
	}
	if avail() != 15*480 {
		t.Fatalf("취소 승인 후 잔여가 복원돼야 한다 %d", avail())
	}
	_ = h.Leave.svc.DB.QueryRow(`SELECT status FROM leave_requests WHERE leave_req_id=?`, leaveID).Scan(&st)
	if st != "cancelled" {
		t.Fatalf("상태 %s", st)
	}
}

// 95-234: 휴가 시작일이 지난 문서도 취소 신청할 수 있지만 「실제로 사용하지 않았음」 확인이 필수다.
func Test95_233_CancelBlockedAfterStart(t *testing.T) {
	e, h, head, staff := new95_161LeaveApp(t)
	led := leaveledger.New(h.Leave.svc.DB)
	if err := led.Enable(staff.UserID, "O01", "2026-01-01"); err != nil {
		t.Fatal(err)
	}
	h.Leave.svc.Now = func() time.Time { return time.Date(2026, 8, 7, 10, 0, 0, 0, time.Local) }
	rr := httptest.NewRecorder()
	rq := httptest.NewRequest(http.MethodPost, "/leaves", strings.NewReader(url.Values{"type_key": {"annual"}, "period_mode": {"days"}, "start_date": {"2026-08-10"}, "end_date": {"2026-08-10"}, "reason": {"x"}}.Encode()))
	rq.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	rq.AddCookie(jwtCookieUserClaims(t, staff))
	e.ServeHTTP(rr, rq)
	leaveID := strings.TrimPrefix(strings.Split(rr.Header().Get("Location"), "?")[0], "/leaves/")
	var arID string
	_ = h.Leave.svc.DB.QueryRow(`SELECT approval_request_id FROM leave_requests WHERE leave_req_id=?`, leaveID).Scan(&arID)
	rr = httptest.NewRecorder()
	rq = httptest.NewRequest(http.MethodPost, "/approvals/"+arID+"/approve", strings.NewReader(""))
	rq.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	rq.AddCookie(jwtCookieUserClaims(t, head))
	e.ServeHTTP(rr, rq)
	h.Leave.svc.Now = func() time.Time { return time.Date(2026, 8, 11, 10, 0, 0, 0, time.Local) } // 시작일 다음 날
	rr = httptest.NewRecorder()
	rq = httptest.NewRequest(http.MethodPost, "/leaves/"+leaveID+"/cancel", strings.NewReader(url.Values{"cancel_reason": {"늦은 취소"}}.Encode()))
	rq.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	rq.AddCookie(jwtCookieUserClaims(t, staff))
	e.ServeHTTP(rr, rq)
	if !strings.Contains(rr.Header().Get("Location"), "err=") {
		t.Fatalf("확인 없이 지난 문서가 취소 신청됐다 %s", rr.Header().Get("Location"))
	}
	var st string
	_ = h.Leave.svc.DB.QueryRow(`SELECT status FROM leave_requests WHERE leave_req_id=?`, leaveID).Scan(&st)
	if st != "approved" {
		t.Fatalf("상태 %s", st)
	}
	// 확인 체크(confirm_past)를 하면 지난 문서도 취소 결재가 상신된다
	rr = httptest.NewRecorder()
	rq = httptest.NewRequest(http.MethodPost, "/leaves/"+leaveID+"/cancel", strings.NewReader(url.Values{"cancel_reason": {"늦은 취소"}, "confirm_past": {"1"}}.Encode()))
	rq.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	rq.AddCookie(jwtCookieUserClaims(t, staff))
	e.ServeHTTP(rr, rq)
	if strings.Contains(rr.Header().Get("Location"), "err=") {
		t.Fatalf("확인했는데 거부됨 %s", rr.Header().Get("Location"))
	}
	var cancelAR string
	_ = h.Leave.svc.DB.QueryRow(`SELECT COALESCE(cancel_request_id,'') FROM leave_requests WHERE leave_req_id=?`, leaveID).Scan(&cancelAR)
	if cancelAR == "" {
		t.Fatal("취소 결재가 상신되지 않았다")
	}
	// 취소 결재가 진행 중이면 다시 신청할 수 없다
	if msg := h.Leave.svc.CancelBlockReason(mustGet(t, h, leaveID)); !strings.Contains(msg, "진행 중") {
		t.Fatalf("중복 취소 신청 차단 %q", msg)
	}
}

func mustGet(t *testing.T, h *Handler, id string) *leaveapp.Request {
	r, err := h.Leave.svc.Get(id)
	if err != nil || r == nil {
		t.Fatal(err)
	}
	return r
}

func Test95_161B_BrowserRemainConsentCancel(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	e, h, head, staff := new95_161LeaveApp(t)
	led := leaveledger.New(h.Leave.svc.DB)
	if err := led.Enable(staff.UserID, "O01", ""); err != nil {
		t.Fatal(err)
	}
	if err := led.AddOpening(staff.UserID, "2026-01-01", "2026-12-31", 5*480, "1"); err != nil {
		t.Fatal(err)
	}
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	shot := filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-161B")
	shot, _ = filepath.Abs(shot)
	cmd := exec.Command("node", "95_161b_leave_remain_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(),
		"PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1",
		"BASE_URL="+srv.URL,
		"STAFF_COOKIE="+jwtCookieVerified(t, staff).Value,
		"HEAD_COOKIE="+jwtCookieVerified(t, head).Value,
		"SCREENSHOT_DIR="+shot,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") || (strings.Contains(s, "playwright") && strings.Contains(s, "install")) {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}
