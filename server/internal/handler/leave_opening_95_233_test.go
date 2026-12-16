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
	"customer-support/internal/service/leaveledger"
)

// 95-233: 경영지원팀이 전 직원의 초기 연차를 직접 입력한다.
func Test95_233_OpeningScreenHRAllOrgs(t *testing.T) {
	e, h, head, staff := new95_161LeaveApp(t) // head=O01 조직관리자, staff=O01 직원
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.GET("/admin/leaves/opening", h.Leave.OpeningForm)
	g.POST("/admin/leaves/opening", h.Leave.OpeningSave)
	db := h.Leave.svc.DB
	h.Leave.svc.Now = func() time.Time { return time.Date(2026, 8, 10, 9, 0, 0, 0, time.Local) }
	_, _ = db.Exec(`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,is_active) VALUES ('O04','O04','경영지원팀','1'),('O02','O02','미디어사업팀','1')`)
	users := repository.NewUserRepo(db)
	hr := &model.User{Username: "fa_admin", PasswordHash: HashPassword("pw"), FullName: "경영지원관리", Role: model.RoleOrgAdmin, IsActive: true, OrgID: "O04", ProfileDone: true}
	other := &model.User{Username: "md1", PasswordHash: HashPassword("pw"), FullName: "미디어직원", Role: model.RoleTech, IsActive: true, OrgID: "O02", ProfileDone: true}
	for _, u := range []*model.User{hr, other} {
		if err := users.Create(u); err != nil {
			t.Fatal(err)
		}
	}
	get := func(u *model.User) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		rq := httptest.NewRequest(http.MethodGet, "/admin/leaves/opening", nil)
		rq.AddCookie(jwtCookieUserClaims(t, u))
		e.ServeHTTP(rr, rq)
		return rr
	}
	post := func(u *model.User, v url.Values) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		rq := httptest.NewRequest(http.MethodPost, "/admin/leaves/opening", strings.NewReader(v.Encode()))
		rq.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
		rq.AddCookie(jwtCookieUserClaims(t, u))
		e.ServeHTTP(rr, rq)
		return rr
	}
	if rr := get(staff); rr.Code != http.StatusForbidden {
		t.Fatalf("일반 직원 접근 %d", rr.Code)
	}
	// 도서관사업팀 관리자는 자기 조직만 보인다
	if b := get(head).Body.String(); !strings.Contains(b, staff.FullName) || strings.Contains(b, other.FullName) {
		t.Fatal("타 조직 관리자는 자기 조직 직원만 봐야 한다")
	}
	// 경영지원팀은 전 조직 직원이 보인다
	rr := get(hr)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), staff.FullName) || !strings.Contains(rr.Body.String(), other.FullName) {
		t.Fatalf("경영지원팀 전체 조회 %d", rr.Code)
	}
	// 0.5일 단위가 아니면 거부, 아무것도 저장 안 됨(95-279: 사용 > 부여는 이제 선사용으로 허용)
	if rr := post(hr, url.Values{"year": {"2026"}, "grant-" + staff.UserID: {"15"}, "used-" + staff.UserID: {"0.3"}}); !strings.Contains(rr.Header().Get("Location"), "err=") {
		t.Fatalf("0.5일 단위 아님 허용 %s", rr.Header().Get("Location"))
	}
	led := leaveledger.New(db)
	if reg, _ := led.IsRegistered(db, staff.UserID); reg {
		t.Fatal("검증 실패인데 저장됐다")
	}
	// 0.5일 단위 아님은 거부
	if rr := post(hr, url.Values{"year": {"2026"}, "grant-" + staff.UserID: {"15.3"}}); !strings.Contains(rr.Header().Get("Location"), "err=") {
		t.Fatal("0.5일 단위가 아닌 값 허용")
	}
	// 정상 저장: 타 조직 직원 포함, 남은 = 부여-사용
	rr = post(hr, url.Values{"year": {"2026"},
		"grant-" + staff.UserID: {"15"}, "used-" + staff.UserID: {"3.5"}, "hire-" + staff.UserID: {"2020-03-02"},
		"grant-" + other.UserID: {"17"}, "used-" + other.UserID: {""},
	})
	if rr.Code != http.StatusSeeOther || strings.Contains(rr.Header().Get("Location"), "err=") {
		t.Fatalf("저장 %d %s", rr.Code, rr.Header().Get("Location"))
	}
	sn, err := led.Snapshot(staff.UserID, "2026-08-10")
	if err != nil || !sn.Registered || sn.Balance.AvailableMinutes != 11*480+240 {
		t.Fatalf("직원 잔여 %+v %v", sn.Balance, err)
	}
	sn2, _ := led.Snapshot(other.UserID, "2026-08-10")
	if sn2.Balance.AvailableMinutes != 17*480 {
		t.Fatalf("타 조직 잔여 %d", sn2.Balance.AvailableMinutes)
	}
	var hire string
	_ = db.QueryRow(`SELECT COALESCE(hire_date,'') FROM employee_profiles WHERE user_id=?`, staff.UserID).Scan(&hire)
	if hire != "2020-03-02" {
		t.Fatalf("입사일 %q", hire)
	}
	// 이미 등록된 직원은 다시 입력해도 중복되지 않는다
	if rr := post(hr, url.Values{"year": {"2026"}, "grant-" + staff.UserID: {"20"}}); strings.Contains(rr.Header().Get("Location"), "err=") == false && !strings.Contains(rr.Header().Get("Location"), "%EA%B1%B4%EB%84%88") {
		t.Fatalf("등록된 직원 건너뜀 안내 없음 %s", rr.Header().Get("Location"))
	}
	if sn, _ := led.Snapshot(staff.UserID, "2026-08-10"); sn.Balance.AvailableMinutes != 11*480+240 {
		t.Fatalf("등록된 직원이 덮어써졌다 %d", sn.Balance.AvailableMinutes)
	}
	// 도서관사업팀 관리자는 타 조직 직원 저장 403
	if rr := post(head, url.Values{"year": {"2026"}, "grant-" + hr.UserID: {"15"}}); rr.Code != http.StatusForbidden {
		t.Fatalf("타 조직 저장 %d", rr.Code)
	}
}
