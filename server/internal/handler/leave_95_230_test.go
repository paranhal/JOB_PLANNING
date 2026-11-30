package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"customer-support/internal/model"
	"customer-support/internal/repository"
	"customer-support/internal/service/leaveledger"
)

// 95-230: 승인 휴가 사용 표시(미등록자), 팀 휴가 일정 열, 역할 계정·C-Level 제외, 역할 계정 신청 차단.

func insLeave230(t *testing.T, h *Handler, id, uid, org, typ, status, start, end string, minutes int) {
	t.Helper()
	if _, err := h.Leave.svc.DB.Exec(`INSERT INTO leave_requests(leave_req_id,org_id,user_id,doc_no,type_key,period_mode,start_date,end_date,work_minutes,reason,status,deduct_minutes)
		VALUES (?,?,?,?,?,'days',?,?,?,'사유',?,0)`, id, org, uid, "D-"+id, typ, start, end, minutes, status); err != nil {
		t.Fatal(err)
	}
}

func TestUnregisteredShowsApprovedUsage230(t *testing.T) {
	_, h, _, staff := new95_161LeaveApp(t)
	led := leaveledger.New(h.Leave.svc.DB)
	insLeave230(t, h, "A1", staff.UserID, "O01", "annual", "approved", "2026-11-13", "2026-11-13", 480)
	insLeave230(t, h, "A2", staff.UserID, "O01", "half", "approved", "2026-11-30", "2026-11-30", 240)
	insLeave230(t, h, "P1", staff.UserID, "O01", "annual", "pending", "2026-12-10", "2026-12-10", 480)
	insLeave230(t, h, "R1", staff.UserID, "O01", "annual", "rejected", "2026-12-11", "2026-12-11", 480)
	insLeave230(t, h, "W1", staff.UserID, "O01", "annual", "withdrawn", "2026-12-12", "2026-12-12", 480)
	insLeave230(t, h, "C1", staff.UserID, "O01", "annual", "cancelled", "2026-12-14", "2026-12-14", 480)
	insLeave230(t, h, "N1", staff.UserID, "O01", "substitute", "approved", "2026-12-15", "2026-12-15", 480) // 차감하지 않는 구분
	insLeave230(t, h, "Y1", staff.UserID, "O01", "annual", "approved", "2025-11-13", "2025-11-13", 480)     // 작년
	sn, err := led.Snapshot(staff.UserID, "2026-11-30")
	if err != nil {
		t.Fatal(err)
	}
	if sn.Registered {
		t.Fatal("미등록이어야 한다")
	}
	if sn.UsedLabel != "1.5일" || sn.PendingLabel != "1일" {
		t.Fatalf("사용=%q 예약=%q want 1.5일/1일", sn.UsedLabel, sn.PendingLabel)
	}
	if sn.GrantedLabel != "—" || !strings.Contains(sn.RemainLabel, "기초 잔액 등록 필요") {
		t.Fatalf("발생=%q 잔여=%q", sn.GrantedLabel, sn.RemainLabel)
	}
}

func TestRegisteredUnchanged230(t *testing.T) {
	_, h, _, staff := new95_161LeaveApp(t)
	led := leaveledger.New(h.Leave.svc.DB)
	if err := led.Enable(staff.UserID, "O01", ""); err != nil {
		t.Fatal(err)
	}
	if err := led.AddOpening(staff.UserID, "2026-01-01", "2026-12-31", 480*5, "1"); err != nil {
		t.Fatal(err)
	}
	insLeave230(t, h, "A1", staff.UserID, "O01", "annual", "approved", "2026-11-13", "2026-11-13", 480)
	sn, _ := led.Snapshot(staff.UserID, "2026-11-30")
	if !sn.Registered || sn.GrantedLabel == "—" || sn.UsedLabel != "0일" {
		t.Fatalf("등록자는 원장 값 그대로여야 한다(차감 0 기록): %+v", sn)
	}
}

func TestMemberRowsExcludeRoleAccounts230(t *testing.T) {
	_, h, head, staff := new95_161LeaveApp(t)
	users := repository.NewUserRepo(h.Leave.svc.DB)
	for _, u := range []*model.User{
		{Username: "v230", PasswordHash: HashPassword("pw"), FullName: "비전", Role: model.RoleVisionAdmin, IsActive: true, OrgID: "O01", ProfileDone: true},
		{Username: "c230", PasswordHash: HashPassword("pw"), FullName: "대표", Role: model.RoleCLevel, IsActive: true, OrgID: "O01", ProfileDone: true},
	} {
		if err := users.Create(u); err != nil {
			t.Fatal(err)
		}
	}
	led := leaveledger.New(h.Leave.svc.DB)
	rows, err := led.OrgMemberRows("O01", "2026-11-30")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range rows {
		names = append(names, r.Name)
		if r.UserID == head.UserID {
			t.Fatal("조직관리자 계정이 목록에 있다")
		}
	}
	if len(rows) != 1 || rows[0].UserID != staff.UserID {
		t.Fatalf("일반 사용자만 남아야 한다: %v", names)
	}
	unreg, nohire, _ := led.GapRows("O01")
	for _, g := range append(unreg, nohire...) {
		if g.UserID != staff.UserID {
			t.Fatalf("미등록·입사일 명단에 역할 계정: %+v", g)
		}
	}
	// 결근 목록
	for _, uid := range []string{head.UserID, staff.UserID} {
		if _, err := h.Leave.svc.DB.Exec(`INSERT INTO leave_absence_records(absence_id,user_id,minutes,kind,created_at) VALUES (?,?,480,'shortage',datetime('now'))`, "AB-"+uid, uid); err != nil {
			t.Fatal(err)
		}
	}
	abs, err := led.AbsenceRows("O01", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(abs) != 1 || abs[0].UserID != staff.UserID {
		t.Fatalf("결근 목록: %+v", abs)
	}
}

func TestTeamScheduleAndOrgIsolation230(t *testing.T) {
	_, h, _, staff := new95_161LeaveApp(t)
	users := repository.NewUserRepo(h.Leave.svc.DB)
	other := &model.User{Username: "o230", PasswordHash: HashPassword("pw"), FullName: "타조직원", Role: model.RoleTech, IsActive: true, OrgID: "O02", ProfileDone: true}
	if err := users.Create(other); err != nil {
		t.Fatal(err)
	}
	insLeave230(t, h, "A1", staff.UserID, "O01", "annual", "approved", "2026-11-13", "2026-11-13", 480)
	insLeave230(t, h, "A2", staff.UserID, "O01", "half", "approved", "2026-11-30", "2026-11-30", 240)
	insLeave230(t, h, "A3", staff.UserID, "O01", "annual", "approved", "2026-12-01", "2026-12-03", 1440)
	insLeave230(t, h, "X1", other.UserID, "O02", "annual", "approved", "2026-11-20", "2026-11-20", 480)
	insLeave230(t, h, "P1", staff.UserID, "O01", "annual", "pending", "2026-12-20", "2026-12-20", 480)
	rows, err := leaveledger.New(h.Leave.svc.DB).OrgMemberRows("O01", "2026-11-30")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("O01 행 %d", len(rows))
	}
	want := "11/13 연차 · 11/30 반차 · 12/1~12/3 연차"
	if rows[0].Schedule != want {
		t.Fatalf("일정=%q want %q", rows[0].Schedule, want)
	}
	if strings.Contains(rows[0].Schedule, "11/20") {
		t.Fatal("타 조직 휴가가 노출됨")
	}
}

func TestRoleAccountCannotApply230(t *testing.T) {
	e, h, head, staff := new95_161LeaveApp(t)
	// 화면: 역할 계정 403 + 안내, 일반 사용자는 200
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/leaves/new", nil)
	req.AddCookie(jwtCookieUserClaims(t, head))
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("역할 계정 화면 %d want 403", rec.Code)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/leaves/new", nil)
	req.AddCookie(jwtCookieUserClaims(t, staff))
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("일반 사용자 화면 %d", rec.Code)
	}
	// 서버: 직접 상신도 거부
	form := url.Values{"type_key": {"annual"}, "period_mode": {"days"}, "start_date": {"2026-12-21"}, "end_date": {"2026-12-21"}, "reason": {"테스트"}}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/leaves", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(jwtCookieUserClaims(t, head))
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("역할 계정 상신 %d want 403", rec.Code)
	}
	var n int
	_ = h.Leave.svc.DB.QueryRow(`SELECT COUNT(*) FROM leave_requests WHERE user_id=?`, head.UserID).Scan(&n)
	if n != 0 {
		t.Fatal("역할 계정 문서가 생성됨")
	}
	// 목록 화면: 작성 버튼 대신 안내, 기존 문서는 그대로 조회
	insLeave230(t, h, "OLD", head.UserID, "O01", "annual", "approved", "2026-11-13", "2026-11-13", 480)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/leaves", nil)
	req.AddCookie(jwtCookieUserClaims(t, head))
	e.ServeHTTP(rec, req)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || strings.Contains(body, `href="/leaves/new"`) || !strings.Contains(body, "개인 계정으로 신청하세요") || !strings.Contains(body, "D-OLD") {
		t.Fatalf("목록 %d 버튼/안내/기존문서 확인 실패", rec.Code)
	}
}
