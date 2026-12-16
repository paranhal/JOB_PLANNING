package handler

import (
	"fmt"
	"github.com/labstack/echo/v4"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"customer-support/internal/model"
	"customer-support/internal/service/leaveledger"
)

type envT struct {
	e *echo.Echo
	h *Handler
}

// 95-280: 승인됐지만 날짜가 안 된 휴가는 「예정」. 오늘은 2026-08-10.

func approvedDoc280(t *testing.T, led *leaveledger.Service, uid, id string, days map[string]int) {
	t.Helper()
	total, first, last := 0, "9999-99-99", ""
	for d, m := range days {
		total += m
		if d < first {
			first = d
		}
		if d > last {
			last = d
		}
	}
	if _, err := led.DB.Exec(`INSERT INTO leave_requests(leave_req_id,org_id,user_id,doc_no,type_key,period_mode,start_date,end_date,work_minutes,reason,status,deduct_minutes)
		VALUES (?,?,?,?,'annual','days',?,?,?,'t','approved',?)`, id, "O01", uid, "VI-"+id, first, last, total, total); err != nil {
		t.Fatal(err)
	}
	for d, m := range days {
		if _, err := led.DB.Exec(`INSERT INTO leave_request_days(leave_req_id, leave_date, minutes) VALUES (?,?,?)`, id, d, m); err != nil {
			t.Fatal(err)
		}
	}
	if err := led.ConsumeApproved(led.DB, uid, id, first, total); err != nil {
		t.Fatal(err)
	}
}

// 박노선 시나리오: 부여 16 · 도래 12 · 예정 2 → 화면 잔여 4, 사용 가능 2.
func setup280(t *testing.T) (*envT, *model.User, *model.User, *leaveledger.Service) {
	e, h, head, staff := new95_161LeaveApp(t)
	mountLeave277(e, h)
	h.Leave.svc.Now = func() time.Time { return time.Date(2026, 8, 10, 9, 0, 0, 0, time.Local) }
	led := leaveledger.New(h.Leave.svc.DB)
	led.Now = h.Leave.svc.Now
	h.Leave.svc.Ledger = led
	if err := led.AddOpeningOn(led.DB, staff.UserID, "2026-01-01", "2026-12-31", 16*480, "1", "초기"); err != nil {
		t.Fatal(err)
	}
	past := map[string]int{}
	for i := 0; i < 12; i++ {
		past[fmt.Sprintf("2026-07-%02d", 1+i)] = 480
	}
	approvedDoc280(t, led, staff.UserID, "LR-P", past)
	approvedDoc280(t, led, staff.UserID, "LR-F", map[string]int{"2026-08-20": 480, "2026-08-21": 480})
	return &envT{e, h}, head, staff, led
}

func Test95_280_ScreensShowScheduled(t *testing.T) {
	x, head, staff, _ := setup280(t)
	// 구성원 표
	body := get277(t, x.e, head, "/admin/leaves")
	if !strings.Contains(body, "data-scheduled") || !strings.Contains(body, "· 예정 2일") || !strings.Contains(body, ">4일") {
		t.Fatalf("구성원 표 문구 없음")
	}
	if !strings.Contains(body, "날짜가 아직 오지 않은") {
		t.Fatal("툴팁 설명 없음")
	}
	// 팀 휴가
	if b := get277(t, x.e, head, "/leaves/team"); !strings.Contains(b, "· 예정 2일") {
		t.Fatal("팀 휴가 예정 표시 없음")
	}
	// 내 연차
	b := get277(t, x.e, staff, "/leaves")
	if !strings.Contains(b, "예정 2일 · 사용 가능 2일") || !strings.Contains(b, "12일") {
		t.Fatalf("내 연차 예정/사용 가능 문구 없음")
	}
	// 신청 폼: 사용 가능은 예정 제외
	b = get277(t, x.e, staff, "/leaves/new")
	if !strings.Contains(b, "data-leave-available") || !strings.Contains(b, "사용 가능 <strong data-available>2일</strong>") || !strings.Contains(b, "예정 2일") {
		t.Fatalf("신청 폼 사용 가능 표시 없음")
	}
	// 수정 패널 문구 + 예정 데이터
	body = get277(t, x.e, head, "/admin/leaves?user_id="+staff.UserID)
	for _, w := range []string{`data-scheduled="2"`, "예정」이라 사용 일수에 넣지 않습니다", "이미 지난 승인 휴가", "data-correct-scheduled", "사용 가능"} {
		if !strings.Contains(body, w) {
			t.Fatalf("수정 패널 누락 %q", w)
		}
	}
}

func Test95_280_ApplyPreviewUsesAvailable(t *testing.T) {
	x, _, staff, _ := setup280(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/leaves/preview?type_key=annual&period_mode=days&start_date=2026-09-07&end_date=2026-09-09", nil)
	req.AddCookie(jwtCookieUserClaims(t, staff))
	x.e.ServeHTTP(rec, req)
	out := rec.Body.String()
	// 3일 신청 − 사용 가능 2일 = 1일 부족
	if rec.Code != http.StatusOK || !strings.Contains(out, `"shortage":true`) || !strings.Contains(out, `"available_label":"2일"`) || !strings.Contains(out, `"scheduled_label":"2일"`) {
		t.Fatalf("preview %d %s", rec.Code, out)
	}
	// 상신: 선택 없으면 거부, advance 선택 시 접수
	form := url.Values{"type_key": {"annual"}, "period_mode": {"days"}, "start_date": {"2026-09-07"}, "end_date": {"2026-09-09"}, "reason": {"예정 포함 검증"}}
	if r := post277(t, x.e, staff, "/leaves", form); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("선택 없음 %d", r.Code)
	}
	form.Set("shortage_mode", "advance")
	if r := post277(t, x.e, staff, "/leaves", form); r.Code != http.StatusSeeOther {
		t.Fatalf("advance %d", r.Code)
	}
}

func Test95_280_CorrectScenario(t *testing.T) {
	x, head, staff, led := setup280(t)
	// 도래 12 < 하한이므로 11 은 거부
	r := post277(t, x.e, head, "/admin/leaves/correct", correctForm(staff.UserID, "16", "11", "너무 작게"))
	if l := loc277(r); !strings.Contains(l, "err=") || !strings.Contains(l, "최소 12일") {
		t.Fatalf("11 거부: %s", l)
	}
	// 부여 17 / 사용 12 → 잔여 5, 예정 2 표기
	r = post277(t, x.e, head, "/admin/leaves/correct", correctForm(staff.UserID, "17", "12", "부여 정정"))
	l := loc277(r)
	if strings.Contains(l, "err=") || !strings.Contains(l, "잔여 5일") || !strings.Contains(l, "예정 2일") {
		t.Fatalf("수정 결과: %s", l)
	}
	var fut int
	_ = led.DB.QueryRow(`SELECT COALESCE(SUM(minutes),0) FROM leave_consumptions WHERE leave_req_id='LR-F'`).Scan(&fut)
	if fut != 2*480 {
		t.Fatalf("예정 소비 행 변경 %d", fut)
	}
	// 이력
	if b := get277(t, x.e, head, "/admin/leaves?user_id="+staff.UserID); !strings.Contains(b, "16일 → 17일") {
		t.Fatal("이력 없음")
	}
}
