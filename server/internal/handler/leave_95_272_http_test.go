package handler

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"customer-support/internal/model"
	"customer-support/internal/repository"
	"customer-support/internal/service/approval"
	"customer-support/internal/service/leaveapp"
	"customer-support/internal/service/leavecalc"
)

func get272(t *testing.T, e interface {
	ServeHTTP(http.ResponseWriter, *http.Request)
}, path string, u *model.User) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(jwtCookieUserClaims(t, u))
	e.ServeHTTP(rec, req)
	return rec
}

func arOf272(t *testing.T, h *Handler, leaveID string) string {
	t.Helper()
	var id string
	if err := h.Leave.svc.DB.QueryRow(`SELECT request_id FROM approval_requests WHERE doc_id=? AND doc_type='leave' ORDER BY submitted_at DESC LIMIT 1`, leaveID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// 95-272: 결재할 문서 상세에 구분·시간·행선지·연락처·업무대행자가 보이고 영문 상태가 노출되지 않는다.
func Test95_272_ApprovalShowLeaveDetail(t *testing.T) {
	e, h, head, staff := new95_160LeaveApp(t)
	as, ae, _ := leavecalc.HalfTimes("am")
	amT := as + "~" + ae
	users := repository.NewUserRepo(h.Leave.svc.DB)
	dep := &model.User{Username: "dep272", PasswordHash: HashPassword("pw"), FullName: "홍대행", Role: model.RoleTech, IsActive: true, OrgID: "O01", ProfileDone: true}
	if err := users.Create(dep); err != nil {
		t.Fatal(err)
	}
	sa := approval.Actor{UserID: staff.UserID, OrgID: "O01", Role: model.RoleTech, Name: "직원"}
	halfID, err := h.Leave.svc.Submit(sa, leaveapp.Input{
		TypeKey: "half", PeriodMode: "hours", StartDate: "2026-12-18", EndDate: "2026-12-18",
		HalfPart: "am", Reason: "병원 진료", Destination: "시립병원", Phone: "010-0000-0000",
		DeputyUserID: dep.UserID,
	})
	if err != nil {
		t.Fatal(err)
	}
	annualID, err := h.Leave.svc.Submit(sa, leaveapp.Input{
		TypeKey: "annual", PeriodMode: "days", StartDate: "2026-12-21", EndDate: "2026-12-22", Reason: "가족 행사",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 반차: 시간 포함
	rec := get272(t, e, "/approvals/"+arOf272(t, h, halfID), head)
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("반차 %d", rec.Code)
	}
	for _, w := range []string{"반차", "2026-12-18", amT, "병원 진료", "시립병원", "010-0000-0000", "홍대행", "1단계", "대기", "지금 결재할 단계", "data-step-current"} {
		if !strings.Contains(body, w) {
			t.Errorf("반차 상세에 %q 없음", w)
		}
	}
	for _, bad := range []string{">pending<", ">approved<", ">rejected<", " pending ", "1 pending"} {
		if strings.Contains(body, bad) {
			t.Errorf("영문 상태 노출 %q", bad)
		}
	}
	if !strings.Contains(body, "/approve") {
		t.Error("승인 버튼 폼 없음")
	}
	// 문서 내용이 승인 버튼보다 앞에 있다
	if strings.Index(body, "data-approval-leave") > strings.Index(body, `action="/approvals/`) {
		t.Error("문서 내용이 버튼 위에 와야 한다")
	}

	// 연차 종일: 시간 문구 없음, 빈 값은 —
	rec = get272(t, e, "/approvals/"+arOf272(t, h, annualID), head)
	body = rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "연차") || !strings.Contains(body, "2026-12-21 ~ 2026-12-22") {
		t.Fatalf("연차 상세 %d", rec.Code)
	}
	if regexp.MustCompile(`2026-12-22 \d{2}:\d{2}`).MatchString(body) {
		t.Error("종일 연차에 시간이 붙었다")
	}
	if !strings.Contains(body, "행선지</span> —") {
		t.Error("빈 행선지는 — 로 표시")
	}

	// 결재함 목록: 구분·기간 한 줄
	rec = get272(t, e, "/approvals/inbox", head)
	body = rec.Body.String()
	if !strings.Contains(body, "data-inbox-summary") || !strings.Contains(body, "반차 · 2026-12-18 "+amT) {
		t.Errorf("결재함 요약 없음")
	}
	if strings.Contains(body, ">leave<") || strings.Contains(body, ">in_progress<") {
		t.Error("결재함에 영문 값 노출")
	}

	// 승인 후: 승인 단계 한글, 영문 없음
	if err := h.Leave.eng.Approve(approval.Actor{UserID: head.UserID, OrgID: "O01", Role: model.RoleOrgAdmin, Name: "팀장"}, arOf272(t, h, halfID), "", ""); err != nil {
		t.Fatal(err)
	}
	rec = get272(t, e, "/approvals/"+arOf272(t, h, halfID), head)
	body = rec.Body.String()
	if !strings.Contains(body, "승인") || strings.Contains(body, ">approved<") {
		t.Error("승인 단계 표시")
	}
	if strings.Contains(body, `action="/approvals/`+arOf272(t, h, halfID)+`/approve"`) {
		t.Error("처리 끝난 문서에 승인 버튼")
	}
}

func Test95_272_CancelRequestShowsOriginal(t *testing.T) {
	e, h, head, staff := new95_160LeaveApp(t)
	ps, pe, _ := leavecalc.HalfTimes("pm")
	pmT := ps + "~" + pe
	sa := approval.Actor{UserID: staff.UserID, OrgID: "O01", Role: model.RoleTech, Name: "직원"}
	id, err := h.Leave.svc.Submit(sa, leaveapp.Input{
		TypeKey: "half", PeriodMode: "hours", StartDate: "2027-01-12", EndDate: "2027-01-12",
		HalfPart: "pm", Reason: "개인 사정", Destination: "자택",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Leave.eng.Approve(approval.Actor{UserID: head.UserID, OrgID: "O01", Role: model.RoleOrgAdmin, Name: "팀장"}, arOf272(t, h, id), "", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Leave.svc.RequestCancel(sa, id, "일정 변경", false); err != nil {
		t.Fatal(err)
	}
	var cancelAR string
	if err := h.Leave.svc.DB.QueryRow(`SELECT request_id FROM approval_requests WHERE doc_type='leave_cancel' AND doc_id=?`, id).Scan(&cancelAR); err != nil {
		t.Fatal(err)
	}
	rec := get272(t, e, "/approvals/"+cancelAR, head)
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("취소 상세 %d", rec.Code)
	}
	for _, w := range []string{"data-leave-cancel-request", "일정 변경", "차감된 연차가 복원", "반차", "2027-01-12 " + pmT, "개인 사정", "자택"} {
		if !strings.Contains(body, w) {
			t.Errorf("취소 상세에 %q 없음", w)
		}
	}
	if strings.Contains(body, ">pending<") {
		t.Error("영문 상태")
	}
	rec = get272(t, e, "/approvals/inbox", head)
	if !strings.Contains(rec.Body.String(), "휴가 취소") {
		t.Error("결재함 종류 한글")
	}
}

func Test95_272_AccessRegression(t *testing.T) {
	e, h, _, staff := new95_160LeaveApp(t)
	users := repository.NewUserRepo(h.Leave.svc.DB)
	sa := approval.Actor{UserID: staff.UserID, OrgID: "O01", Role: model.RoleTech, Name: "직원"}
	id, err := h.Leave.svc.Submit(sa, leaveapp.Input{TypeKey: "annual", PeriodMode: "days", StartDate: "2026-12-28", EndDate: "2026-12-28", Reason: "권한"})
	if err != nil {
		t.Fatal(err)
	}
	other := &model.User{Username: "oth272", PasswordHash: HashPassword("pw"), FullName: "타조직", Role: model.RoleTech, IsActive: true, OrgID: "O02", ProfileDone: true}
	if err := users.Create(other); err != nil {
		t.Fatal(err)
	}
	rec := get272(t, e, "/approvals/"+arOf272(t, h, id), other)
	if rec.Code != http.StatusForbidden {
		t.Errorf("타 조직 사용자는 403 이어야 한다: %d", rec.Code)
	}
	// 읽기 전용 계정(조직관리자)은 승인 버튼이 없다
	ro := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/approvals/"+arOf272(t, h, id), nil)
	req.AddCookie(jwtCookieReadOnly(t, model.RoleOrgAdmin))
	e.ServeHTTP(ro, req)
	if ro.Code == http.StatusOK && strings.Contains(ro.Body.String(), `/approve"`) {
		t.Error("읽기 전용인데 승인 버튼이 보인다")
	}
}

// 95-272 브라우저: 전/후 스크린샷과 390px 가로 스크롤 검사. SHOT_TAG=before 로 돌리면 접두사만 바뀐다.
func Test95_272_BrowserScreens(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	e, h, head, staff := new95_160LeaveApp(t)
	users := repository.NewUserRepo(h.Leave.svc.DB)
	dep := &model.User{Username: "dep272b", PasswordHash: HashPassword("pw"), FullName: "홍대행", Role: model.RoleTech, IsActive: true, OrgID: "O01", ProfileDone: true}
	if err := users.Create(dep); err != nil {
		t.Fatal(err)
	}
	sa := approval.Actor{UserID: staff.UserID, OrgID: "O01", Role: model.RoleTech, Name: "직원"}
	half, err := h.Leave.svc.Submit(sa, leaveapp.Input{TypeKey: "half", PeriodMode: "hours", StartDate: "2026-12-18", EndDate: "2026-12-18",
		HalfPart: "am", Reason: "병원 진료", Destination: "시립병원", Phone: "010-0000-0000", DeputyUserID: dep.UserID})
	if err != nil {
		t.Fatal(err)
	}
	annual, err := h.Leave.svc.Submit(sa, leaveapp.Input{TypeKey: "annual", PeriodMode: "days", StartDate: "2026-12-21", EndDate: "2026-12-22", Reason: "가족 행사"})
	if err != nil {
		t.Fatal(err)
	}
	cx, err := h.Leave.svc.Submit(sa, leaveapp.Input{TypeKey: "half", PeriodMode: "hours", StartDate: "2027-01-12", EndDate: "2027-01-12", HalfPart: "pm", Reason: "개인 사정"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Leave.eng.Approve(approval.Actor{UserID: head.UserID, OrgID: "O01", Role: model.RoleOrgAdmin, Name: "팀장"}, arOf272(t, h, cx), "", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Leave.svc.RequestCancel(sa, cx, "일정 변경", false); err != nil {
		t.Fatal(err)
	}
	var cancelAR string
	_ = h.Leave.svc.DB.QueryRow(`SELECT request_id FROM approval_requests WHERE doc_type='leave_cancel' AND doc_id=?`, cx).Scan(&cancelAR)
	staticDir, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-272"))
	_ = os.MkdirAll(shot, 0o755)
	paths := `{"반차":"/approvals/` + arOf272(t, h, half) + `","연차":"/approvals/` + arOf272(t, h, annual) + `","취소신청":"/approvals/` + cancelAR + `","결재함":"/approvals/inbox"}`
	tag := os.Getenv("SHOT_TAG")
	if tag == "" {
		tag = "after"
	}
	cmd := exec.Command("node", "95_272_approval_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"HEAD_COOKIE="+jwtCookieVerified(t, head).Value, "SCREENSHOT_DIR="+shot, "SHOT_TAG="+tag, "PATHS="+paths)
	if out, err := cmd.CombinedOutput(); err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "브라우저 실행 실패") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}
