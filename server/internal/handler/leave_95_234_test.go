package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-234: 관리자 직접 취소 권한·화면·취소 문서함·업무 시스템 반영 해제.

type env234 struct {
	e     *echo.Echo
	h     *Handler
	head  *model.User // 도서관사업팀(O01) 조직관리자
	staff *model.User
}

func newEnv234(t *testing.T) env234 {
	e, h, head, staff := new95_161LeaveApp(t)
	return env234{e, h, head, staff}
}

func (v env234) post(t *testing.T, u *model.User, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	req.AddCookie(jwtCookieUserClaims(t, u))
	v.e.ServeHTTP(rec, req)
	return rec
}

func (v env234) get(t *testing.T, u *model.User, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(jwtCookieUserClaims(t, u))
	v.e.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// approvedDoc staff 가 연차를 상신하고 head 가 승인한 문서 id.
func (v env234) approvedDoc(t *testing.T, date string) string {
	t.Helper()
	rec := v.post(t, v.staff, "/leaves", url.Values{"type_key": {"annual"}, "period_mode": {"days"}, "start_date": {date}, "end_date": {date}, "reason": {"연차"}})
	id := strings.TrimPrefix(strings.Split(rec.Header().Get("Location"), "?")[0], "/leaves/")
	if !strings.HasPrefix(id, "LR-") {
		t.Fatalf("상신 실패 %d %s", rec.Code, rec.Header().Get("Location"))
	}
	var arID string
	_ = v.h.Leave.svc.DB.QueryRow(`SELECT approval_request_id FROM leave_requests WHERE leave_req_id=?`, id).Scan(&arID)
	v.post(t, v.head, "/approvals/"+arID+"/approve", url.Values{})
	var st string
	_ = v.h.Leave.svc.DB.QueryRow(`SELECT status FROM leave_requests WHERE leave_req_id=?`, id).Scan(&st)
	if st != "approved" {
		t.Fatalf("승인 상태 %s", st)
	}
	return id
}

func (v env234) status(id string) string {
	var st string
	_ = v.h.Leave.svc.DB.QueryRow(`SELECT status FROM leave_requests WHERE leave_req_id=?`, id).Scan(&st)
	return st
}

func (v env234) mkUser(t *testing.T, name string, role, org string) *model.User {
	t.Helper()
	u := &model.User{Username: name, PasswordHash: HashPassword("pw"), FullName: name, Role: role, IsActive: true, OrgID: org, ProfileDone: true}
	if err := repository.NewUserRepo(v.h.Leave.svc.DB).Create(u); err != nil {
		t.Fatal(err)
	}
	return u
}

func TestAdminCancelPermissions234(t *testing.T) {
	v := newEnv234(t)
	reason := url.Values{"cancel_reason": {"관리자 직접 취소 사유"}, "confirm_past": {"1"}}
	// 권한 없음: 일반 직원(본인 문서라도), 타 조직 조직관리자, C-Level
	id := v.approvedDoc(t, "2026-12-14")
	other := v.mkUser(t, "adm_o02", model.RoleOrgAdmin, "O02")
	clevel := v.mkUser(t, "cl234", model.RoleCLevel, "O01")
	for _, u := range []*model.User{v.staff, other, clevel} {
		if rec := v.post(t, u, "/leaves/"+id+"/admin-cancel", reason); rec.Code != http.StatusForbidden {
			t.Fatalf("%s 직접 취소 %d want 403", u.Username, rec.Code)
		}
	}
	if v.status(id) != "approved" {
		t.Fatalf("권한 없는 요청으로 상태가 바뀜 %s", v.status(id))
	}
	// 화면: 일반 직원에게는 관리자 취소 버튼이 없고, 조직관리자에게는 있다
	if _, body := v.get(t, v.staff, "/leaves/"+id); strings.Contains(body, "data-admin-cancel") {
		t.Fatal("일반 직원에게 관리자 취소 버튼이 보인다")
	}
	if _, body := v.get(t, v.head, "/leaves/"+id); !strings.Contains(body, "data-admin-cancel") {
		t.Fatal("조직관리자에게 관리자 취소 버튼이 없다")
	}
	// 경영지원팀 관리자(전 조직)·vsadmin 은 타 조직 문서도 취소할 수 있다
	var hr string
	_ = v.h.Leave.svc.DB.QueryRow(`SELECT org_id FROM orgs WHERE org_name LIKE '%경영지원%' ORDER BY org_id LIMIT 1`).Scan(&hr)
	if hr == "" {
		t.Skip("경영지원팀 조직이 없다")
	}
	hrAdmin := v.mkUser(t, "adm_hr", model.RoleOrgAdmin, hr)
	rec := v.post(t, hrAdmin, "/leaves/"+id+"/admin-cancel", reason)
	if rec.Code != http.StatusSeeOther || strings.Contains(rec.Header().Get("Location"), "err=") || v.status(id) != "cancelled" {
		t.Fatalf("경영지원팀 관리자 취소 %d %s 상태=%s", rec.Code, rec.Header().Get("Location"), v.status(id))
	}
	id2 := v.approvedDoc(t, "2026-12-15")
	vs := v.mkUser(t, "vs234", model.RoleVisionAdmin, "O01")
	if rec := v.post(t, vs, "/leaves/"+id2+"/admin-cancel", reason); v.status(id2) != "cancelled" {
		t.Fatalf("vsadmin 취소 %d 상태=%s", rec.Code, v.status(id2))
	}
	id3 := v.approvedDoc(t, "2026-12-16")
	if rec := v.post(t, v.head, "/leaves/"+id3+"/admin-cancel", url.Values{"cancel_reason": {"짧음"}, "confirm_past": {"1"}}); !strings.Contains(rec.Header().Get("Location"), "err=") || v.status(id3) != "approved" {
		t.Fatalf("5자 미만 사유 %s 상태=%s", rec.Header().Get("Location"), v.status(id3))
	}
	if rec := v.post(t, v.head, "/leaves/"+id3+"/admin-cancel", reason); v.status(id3) != "cancelled" {
		t.Fatalf("해당 조직 조직관리자 취소 %d 상태=%s", rec.Code, v.status(id3))
	}
	// 이미 취소된 문서는 다시 취소되지 않는다
	if rec := v.post(t, v.head, "/leaves/"+id3+"/admin-cancel", reason); !strings.Contains(rec.Header().Get("Location"), "err=") {
		t.Fatalf("이미 취소된 문서 재취소 %s", rec.Header().Get("Location"))
	}
}

func TestCancelFolderAndStaffLeavesRelease234(t *testing.T) {
	v := newEnv234(t)
	id := v.approvedDoc(t, "2026-12-17")
	repo := repository.NewStaffLeaveRepo(v.h.Leave.svc.DB)
	if !repo.IsNameOnLeave(v.staff.UserID, "2026-12-17") {
		t.Fatal("승인 후 업무 시스템에 휴가가 반영되지 않았다")
	}
	if list, err := repo.ListInRange("2026-12-01", "2026-12-31"); err != nil || len(list) != 1 {
		t.Fatalf("일정표 조회 %d err=%v", len(list), err)
	}
	// 취소 전: 기본 목록에 있고 취소 문서함에는 없다
	var docNo string
	_ = v.h.Leave.svc.DB.QueryRow(`SELECT doc_no FROM leave_requests WHERE leave_req_id=?`, id).Scan(&docNo)
	if _, body := v.get(t, v.staff, "/leaves"); !strings.Contains(body, docNo) {
		t.Fatal("기본 목록에 문서가 없다")
	}
	rec := v.post(t, v.head, "/leaves/"+id+"/admin-cancel", url.Values{"cancel_reason": {"본인 요청으로 철회"}, "confirm_past": {"1"}})
	if strings.Contains(rec.Header().Get("Location"), "err=") {
		t.Fatalf("취소 실패 %s", rec.Header().Get("Location"))
	}
	if repo.IsNameOnLeave(v.staff.UserID, "2026-12-17") {
		t.Fatal("취소 후에도 업무 시스템에 휴가가 남아 있다")
	}
	if list, _ := repo.ListInRange("2026-12-01", "2026-12-31"); len(list) != 0 {
		t.Fatalf("취소 후 일정표 %d", len(list))
	}
	// 취소 후: 기본 목록에서 빠지고 취소 문서함에서 보이며, 원 문서는 보존된다
	if _, body := v.get(t, v.staff, "/leaves"); strings.Contains(body, docNo) {
		t.Fatal("취소된 문서가 기본 목록에 남아 있다")
	}
	code, body := v.get(t, v.staff, "/leaves?folder=cancelled")
	if code != http.StatusOK || !strings.Contains(body, docNo) || !strings.Contains(body, "취소 문서함 (1)") {
		t.Fatalf("취소 문서함 %d", code)
	}
	if _, body := v.get(t, v.staff, "/leaves/"+id); !strings.Contains(body, "data-leave-cancelled") || !strings.Contains(body, "관리자 취소") || !strings.Contains(body, "본인 요청으로 철회") {
		t.Fatal("취소 정보가 문서 상세에 보이지 않는다")
	}
	var n int
	_ = v.h.Leave.svc.DB.QueryRow(`SELECT COUNT(*) FROM leave_requests WHERE leave_req_id=?`, id).Scan(&n)
	if n != 1 {
		t.Fatal("원 문서가 삭제됐다")
	}
}

func TestPastCancelFormShowsConfirm234(t *testing.T) {
	v := newEnv234(t)
	id := v.approvedDoc(t, "2026-12-18")
	// 과거 날짜로 보이게 시계를 앞으로 보낸다
	v.h.Leave.svc.Now = func() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local) }
	_, body := v.get(t, v.staff, "/leaves/"+id)
	if !strings.Contains(body, "data-cancel-past") || !strings.Contains(body, "data-confirm-past") || !strings.Contains(body, "이미 지난 휴가입니다") {
		t.Fatal("지난 연차 취소 확인 문구·체크가 없다")
	}
	rec := v.post(t, v.staff, "/leaves/"+id+"/cancel", url.Values{"cancel_reason": {"사용 안 함"}})
	if !strings.Contains(rec.Header().Get("Location"), "err=") {
		t.Fatalf("확인 체크 없이 신청됨 %s", rec.Header().Get("Location"))
	}
	v.h.Leave.svc.Now = nil
}

func TestHalfFormHasRadioAndReadonlyTimes234(t *testing.T) {
	v := newEnv234(t)
	code, body := v.get(t, v.staff, "/leaves/new")
	if code != http.StatusOK {
		t.Fatalf("폼 %d", code)
	}
	for _, w := range []string{`data-half-am`, `data-half-pm`, `name="half_part"`, `data-half-time`, `data-half-end`, `readonly`, "오전 반차", "오후 반차"} {
		if !strings.Contains(body, w) {
			t.Errorf("반차 폼에 %q 없음", w)
		}
	}
	if strings.Contains(body, `type="time" name="start_time" data-half-time value`) && !strings.Contains(body, `data-half-time readonly`) {
		t.Error("반차 시작 시각이 읽기 전용이 아니다")
	}
}
