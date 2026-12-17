package leaveledger

import (
	"testing"
	"time"

	"customer-support/internal/service/leavecalc"
)

// 95-281: 예약 = 결재 중 + 승인 후 미도래(문서의 일자 > 오늘). 오늘은 2026-06-01.

// docOnly 소비 없이 문서만 만든다(소비가 문서에 안 묶인 경우 = deduct_minutes 0).
func docOnly281(t *testing.T, s *Service, uid, id, status, typ string, days map[string]int) {
	t.Helper()
	first, last, total := "9999-99-99", "", 0
	for d, m := range days {
		total += m
		if d < first {
			first = d
		}
		if d > last {
			last = d
		}
	}
	if _, err := s.DB.Exec(`INSERT INTO leave_requests(leave_req_id,org_id,user_id,doc_no,type_key,period_mode,start_date,end_date,work_minutes,reason,status,deduct_minutes)
		VALUES (?,?,?,?,?,'days',?,?,?,'t',?,0)`, id, "O01", uid, "VI-"+id, typ, first, last, total, status); err != nil {
		t.Fatal(err)
	}
	for d, m := range days {
		if _, err := s.DB.Exec(`INSERT INTO leave_request_days(leave_req_id, leave_date, minutes) VALUES (?,?,?)`, id, d, m); err != nil {
			t.Fatal(err)
		}
	}
}

func setup281(t *testing.T) (*Service, string) {
	s, uid := testLedger(t)
	if err := s.AddOpeningOn(s.DB, uid, "2026-01-01", "2026-12-31", 20*480, "10", "초기"); err != nil {
		t.Fatal(err)
	}
	return s, uid
}

func TestReserved281_UntiedApprovedFutureReservesAndAvailableIsRemainMinusReserved(t *testing.T) {
	s, uid := setup281(t)
	docOnly281(t, s, uid, "LR-A", "approved", "annual", map[string]int{"2026-06-24": 480, "2026-06-30": 480})
	b := bal281(t, s, uid)
	if b.ScheduledMinutes != 960 || b.ReservedMinutes != 960 || b.UsedMinutes != 0 || b.RemainMinutes != 20*480 || b.AvailableMinutes != 18*480 {
		t.Fatalf("%+v", b)
	}
	sn, _ := s.Snapshot(uid, "2026-06-01")
	if sn.RemainLabel != "20일" || sn.ReservedLabel != "2일" || sn.AvailableLabel != "18일" || sn.UsedLabel != "0일" || sn.ReservedTitle != "결재 중 0일 · 승인 후 미도래 2일" || sn.RemainText != "20일" {
		t.Fatalf("snap %+v", sn)
	}
}

func bal281(t *testing.T, s *Service, uid string) leavecalc.Balance {
	t.Helper()
	b, err := s.Balance(uid, "2026-06-01")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestReserved281_TodayIsUsedPastIsUsed(t *testing.T) {
	s, uid := setup281(t)
	docOnly281(t, s, uid, "LR-T", "approved", "annual", map[string]int{"2026-06-01": 480, "2026-05-30": 480})
	if b := bal281(t, s, uid); b.ScheduledMinutes != 0 || b.ReservedMinutes != 0 {
		t.Fatalf("오늘·과거는 예약 아님 %+v", b)
	}
}

func TestReserved281_MultiDayPartialAndHalfDay(t *testing.T) {
	s, uid := setup281(t)
	// 5/30~6/03 중 6/02, 6/03 만 미래, 반일 포함
	docOnly281(t, s, uid, "LR-M", "approved", "annual", map[string]int{"2026-05-30": 480, "2026-06-01": 480, "2026-06-02": 480, "2026-06-03": 240})
	if b := bal281(t, s, uid); b.ScheduledMinutes != 720 || b.ReservedMinutes != 720 {
		t.Fatalf("부분 경과·반일 %+v", b)
	}
}

func TestReserved281_PendingPlusApprovedFuture(t *testing.T) {
	s, uid := setup281(t)
	docOnly281(t, s, uid, "LR-A", "approved", "annual", map[string]int{"2026-06-24": 480})
	if _, err := s.DB.Exec(`INSERT INTO leave_requests(leave_req_id,org_id,user_id,doc_no,type_key,period_mode,start_date,end_date,work_minutes,reason,status,deduct_minutes)
		VALUES ('LR-P','O01',?,'VI-P','annual','days','2026-07-01','2026-07-01',480,'t','pending',480)`, uid); err != nil {
		t.Fatal(err)
	}
	b := bal281(t, s, uid)
	if b.PendingMinutes != 480 || b.ScheduledMinutes != 480 || b.ReservedMinutes != 960 || b.AvailableMinutes != b.RemainMinutes-960 {
		t.Fatalf("결재 중 + 승인 미도래 합산 %+v", b)
	}
	sn, _ := s.Snapshot(uid, "2026-06-01")
	if sn.ReservedLabel != "2일" || sn.ReservedTitle != "결재 중 1일 · 승인 후 미도래 1일" {
		t.Fatalf("snap %+v", sn)
	}
}

func TestReserved281_NoDayRowsFallsBackToRangeAndWorkMinutes(t *testing.T) {
	s, uid := setup281(t)
	// 일자 행 없음: 6/01~6/04(4일) work 1920 → 오늘 이후 3일분 1440
	if _, err := s.DB.Exec(`INSERT INTO leave_requests(leave_req_id,org_id,user_id,doc_no,type_key,period_mode,start_date,end_date,work_minutes,reason,status,deduct_minutes)
		VALUES ('LR-N','O01',?,'VI-N','annual','days','2026-06-01','2026-06-04',1920,'t','approved',0)`, uid); err != nil {
		t.Fatal(err)
	}
	if b := bal281(t, s, uid); b.ScheduledMinutes != 1440 {
		t.Fatalf("대체 계산 %d", b.ScheduledMinutes)
	}
}

func TestReserved281_CancelPendingCancelledRejectedWithdrawnExcluded(t *testing.T) {
	s, uid := setup281(t)
	for i, st := range []string{"cancelled", "rejected", "withdrawn", "draft"} {
		docOnly281(t, s, uid, "LR-X"+st, st, "annual", map[string]int{"2026-07-0" + string(rune('1'+i)): 480})
	}
	docOnly281(t, s, uid, "LR-CP", "approved", "annual", map[string]int{"2026-07-09": 480})
	if _, err := s.DB.Exec(`UPDATE leave_requests SET cancel_request_id='AR-1' WHERE leave_req_id='LR-CP'`); err != nil {
		t.Fatal(err)
	}
	if b := bal281(t, s, uid); b.ScheduledMinutes != 0 || b.ReservedMinutes != 0 {
		t.Fatalf("제외 대상이 예약에 들어갔다 %+v", b)
	}
}

func TestReserved281_NonDeductingTypeExcluded(t *testing.T) {
	s, uid := setup281(t)
	docOnly281(t, s, uid, "LR-R", "approved", "military_training", map[string]int{"2026-06-24": 480})
	if b := bal281(t, s, uid); b.ScheduledMinutes != 0 {
		t.Fatalf("예비군은 연차 차감 아님 %+v", b)
	}
}

func TestReserved281_TiedConsumptionNotDoubleCounted(t *testing.T) {
	s, uid := setup281(t)
	approved280(t, s, uid, "LR-T", map[string]int{"2026-06-24": 480, "2026-06-25": 480})
	b := bal281(t, s, uid)
	// 소비에 묶인 경우도 같은 값: 잔여 20, 예약 2, 사용 가능 18
	if b.ScheduledMinutes != 960 || b.ScheduledInLedgerMin != 960 || b.UsedMinutes != 0 || b.RemainMinutes != 20*480 || b.AvailableMinutes != 18*480 {
		t.Fatalf("%+v", b)
	}
}

func TestReserved281_ClockAdvanceTurnsReservedIntoUsed(t *testing.T) {
	s, uid := setup281(t)
	docOnly281(t, s, uid, "LR-C", "approved", "annual", map[string]int{"2026-06-10": 480})
	s.Now = func() time.Time { return time.Date(2026, 6, 11, 10, 0, 0, 0, time.UTC) }
	b, err := s.Balance(uid, "2026-06-11")
	if err != nil {
		t.Fatal(err)
	}
	// 소비 미연결 문서는 날짜가 지나도 사용에 자동으로 넣지 않는다(원장 불변). 예약만 사라진다.
	if b.ScheduledMinutes != 0 || b.ReservedMinutes != 0 {
		t.Fatalf("날짜 경과 후 예약 남음 %+v", b)
	}
}

func TestReserved281_CorrectLowerBoundUsesInLedgerOnly(t *testing.T) {
	s, uid := setup281(t)
	// 소비 미연결 예약 2일 + 소비 연결 예정 1일 → 하한은 도래분만(수정 후 잔여는 부여−사용)
	docOnly281(t, s, uid, "LR-U", "approved", "annual", map[string]int{"2026-06-24": 480, "2026-06-25": 480})
	approved280(t, s, uid, "LR-T", map[string]int{"2026-06-26": 480})
	st, err := s.CorrectionStateOf(uid)
	if err != nil {
		t.Fatal(err)
	}
	if st.ScheduledMin != 3*480 || st.UsedMin != 0 || st.LeaveUsedMin != 0 {
		t.Fatalf("%+v", st)
	}
}
