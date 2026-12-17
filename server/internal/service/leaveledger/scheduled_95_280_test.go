package leaveledger

import (
	"fmt"
	"testing"
	"time"

	"customer-support/internal/service/leavecalc"
)

// 95-280: 결재 완료됐지만 날짜가 안 된 휴가는 「사용」이 아니라 「예정」.

// approved280 승인된 휴가 문서(일자별 분)와 그 소비 행을 만든다. 승인 시점의 소비는 원장 규칙 그대로(ConsumeApproved).
func approved280(t *testing.T, s *Service, uid, id string, days map[string]int) {
	t.Helper()
	total := 0
	first, last := "9999-99-99", ""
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
		VALUES (?,?,?,?,'annual','days',?,?,?,'t','approved',?)`, id, "O01", uid, "VI-"+id, first, last, total, total); err != nil {
		t.Fatal(err)
	}
	for d, m := range days {
		if _, err := s.DB.Exec(`INSERT INTO leave_request_days(leave_req_id, leave_date, minutes) VALUES (?,?,?)`, id, d, m); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ConsumeApproved(s.DB, uid, id, first, total); err != nil {
		t.Fatal(err)
	}
}

func past12(t *testing.T, s *Service, uid string) {
	days := map[string]int{}
	for i := 0; i < 12; i++ {
		days[fmt.Sprintf("2026-05-%02d", 4+i)] = 480
	}
	approved280(t, s, uid, "LR-PAST", days)
}

func setup280(t *testing.T) (*Service, string) {
	s, uid := testLedger(t) // 오늘 2026-06-01
	if err := s.AddOpeningOn(s.DB, uid, "2026-01-01", "2026-12-31", 16*480, "1", "초기"); err != nil {
		t.Fatal(err)
	}
	return s, uid
}

func bal280(t *testing.T, s *Service, uid string) leavecalc.Balance {
	t.Helper()
	b, err := s.Balance(uid, "2026-06-01")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func Test95_280_FutureDaysAreScheduledNotUsed(t *testing.T) {
	s, uid := setup280(t)
	past12(t, s, uid)
	approved280(t, s, uid, "LR-FUT", map[string]int{"2026-06-10": 480, "2026-06-11": 480})
	b := bal280(t, s, uid)
	if b.UsedMinutes != 12*480 || b.ScheduledMinutes != 2*480 || b.RemainMinutes != 4*480 || b.AvailableMinutes != 2*480 {
		t.Fatalf("used=%d sched=%d remain=%d avail=%d", b.UsedMinutes, b.ScheduledMinutes, b.RemainMinutes, b.AvailableMinutes)
	}
	sn, _ := s.Snapshot(uid, "2026-06-01")
	if sn.RemainLabel != "4일" || sn.ScheduledLabel != "2일" || sn.AvailableLabel != "2일" || sn.UsedLabel != "12일" || sn.RemainText != "4일" || sn.ReservedLabel != "2일" {
		t.Fatalf("snapshot %+v", sn)
	}
	// 예정이 없으면 덧붙이지 않는다
	s2, uid2 := setup280(t)
	past12(t, s2, uid2)
	if sn2, _ := s2.Snapshot(uid2, "2026-06-01"); sn2.RemainText != "4일" || sn2.ScheduledMin != 0 {
		t.Fatalf("no scheduled %+v", sn2)
	}
}

func Test95_280_TodayBoundary(t *testing.T) {
	s, uid := setup280(t)
	approved280(t, s, uid, "LR-TODAY", map[string]int{"2026-06-01": 480}) // 오늘 = 사용
	approved280(t, s, uid, "LR-TMR", map[string]int{"2026-06-02": 480})   // 내일 = 예정
	b := bal280(t, s, uid)
	if b.UsedMinutes != 480 || b.ScheduledMinutes != 480 {
		t.Fatalf("used=%d sched=%d", b.UsedMinutes, b.ScheduledMinutes)
	}
}

func Test95_280_MultiDayPartial(t *testing.T) {
	s, uid := setup280(t)
	approved280(t, s, uid, "LR-MULTI", map[string]int{"2026-05-31": 480, "2026-06-01": 480, "2026-06-02": 480})
	b := bal280(t, s, uid)
	if b.UsedMinutes != 2*480 || b.ScheduledMinutes != 480 {
		t.Fatalf("used=%d sched=%d", b.UsedMinutes, b.ScheduledMinutes)
	}
}

func Test95_280_HalfDay(t *testing.T) {
	s, uid := setup280(t)
	approved280(t, s, uid, "LR-HALF", map[string]int{"2026-06-05": 240})
	b := bal280(t, s, uid)
	if b.ScheduledMinutes != 240 || b.UsedMinutes != 0 || leavecalc.FormatDays(b.ScheduledMinutes) != "0.5일" {
		t.Fatalf("%+v", b)
	}
}

func Test95_280_CancelRestoresScheduled(t *testing.T) {
	s, uid := setup280(t)
	approved280(t, s, uid, "LR-FUT", map[string]int{"2026-06-10": 480, "2026-06-11": 480})
	if _, err := s.RestoreApprovedExpired(s.DB, uid, "LR-FUT"); err != nil {
		t.Fatal(err)
	}
	// 취소 처리와 같이 문서 상태도 cancelled
	_, _ = s.DB.Exec(`UPDATE leave_requests SET status='cancelled' WHERE leave_req_id='LR-FUT'`)
	b := bal280(t, s, uid)
	if b.ScheduledMinutes != 0 || b.UsedMinutes != 0 || b.RemainMinutes != 16*480 || b.AvailableMinutes != 16*480 {
		t.Fatalf("cancel %+v", b)
	}
}

func Test95_280_DateElapsedBecomesUsed(t *testing.T) {
	s, uid := setup280(t)
	approved280(t, s, uid, "LR-FUT", map[string]int{"2026-06-10": 480, "2026-06-11": 480})
	if b := bal280(t, s, uid); b.ScheduledMinutes != 960 {
		t.Fatalf("before %d", b.ScheduledMinutes)
	}
	// 시계를 하루 지나게(6/10 → 오늘) 하면 원장 변경 없이 한 건만 사용으로 넘어간다.
	s.Now = func() time.Time { return time.Date(2026, 6, 10, 10, 0, 0, 0, time.UTC) }
	b, _ := s.Balance(uid, "2026-06-10")
	if b.UsedMinutes != 480 || b.ScheduledMinutes != 480 {
		t.Fatalf("6/10 used=%d sched=%d", b.UsedMinutes, b.ScheduledMinutes)
	}
	s.Now = func() time.Time { return time.Date(2026, 6, 12, 10, 0, 0, 0, time.UTC) }
	b, _ = s.Balance(uid, "2026-06-12")
	if b.UsedMinutes != 960 || b.ScheduledMinutes != 0 || b.RemainMinutes != 14*480 {
		t.Fatalf("6/12 used=%d sched=%d remain=%d", b.UsedMinutes, b.ScheduledMinutes, b.RemainMinutes)
	}
}

func Test95_280_ApplyValidationUsesAvailable(t *testing.T) {
	s, uid := setup280(t)
	past12(t, s, uid)
	approved280(t, s, uid, "LR-FUT", map[string]int{"2026-06-10": 480, "2026-06-11": 480})
	// 화면 잔여 4일, 사용 가능 2일 → 3일 신청은 1일 부족
	if _, _, _, err := s.PlanDeduction(s.DB, uid, leavecalc.TypeAnnual, 3*480, "2026-06-15", ""); err != leavecalc.ErrAbsenceConsent {
		t.Fatalf("부족 판정 err=%v", err)
	}
	d, a, adv, err := s.PlanDeduction(s.DB, uid, leavecalc.TypeAnnual, 3*480, "2026-06-15", "advance")
	if err != nil || d != 2*480 || a != 0 || adv != 480 {
		t.Fatalf("d=%d a=%d adv=%d err=%v", d, a, adv, err)
	}
	if d, a, adv, err = s.PlanDeduction(s.DB, uid, leavecalc.TypeAnnual, 2*480, "2026-06-15", ""); err != nil || d != 2*480 || a != 0 || adv != 0 {
		t.Fatalf("2일은 통과: %d %d %d %v", d, a, adv, err)
	}
}

func Test95_280_AdvanceAndScheduledTogether(t *testing.T) {
	s, uid := setup280(t)
	past12(t, s, uid)
	approved280(t, s, uid, "LR-FUT", map[string]int{"2026-06-10": 480, "2026-06-11": 480})
	if err := s.RecordAdvance(s.DB, uid, "LR-ADV", "leave", "", 3*480, uid); err != nil {
		t.Fatal(err)
	}
	// 사용 가능 2일은 선사용 3일 중 2일을 즉시 정산하고 1일이 남는다 → 사용 가능 −1, 화면 잔여 −1+예정 2 = 1
	b := bal280(t, s, uid)
	if b.RemainMinutes != 480 || b.AvailableMinutes != -480 || b.AdvanceMinutes != 480 {
		t.Fatalf("%+v", b)
	}
}

// 수정(95-280): 하한은 도래한 승인 휴가 분만, 예정 행은 건드리지 않는다.
func Test95_280_CorrectLowerBoundIgnoresScheduled(t *testing.T) {
	s, uid := testLedger(t)
	if err := s.AddOpeningOn(s.DB, uid, "2026-01-01", "2026-12-31", 15*480, "1", "초기"); err != nil {
		t.Fatal(err)
	}
	past12(t, s, uid)
	approved280(t, s, uid, "LR-FUT", map[string]int{"2026-06-10": 480, "2026-06-11": 480})
	st, _ := s.CorrectionStateOf(uid)
	if st.UsedMin != 12*480 || st.ScheduledMin != 2*480 || st.LeaveUsedMin != 12*480 {
		t.Fatalf("state %+v", st)
	}
	var futBefore int
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(minutes),0) FROM leave_consumptions WHERE leave_req_id='LR-FUT'`).Scan(&futBefore)

	res, err := s.CorrectYear(uid, "O01", "admin", "부여 정정", 16*480, 12*480)
	if err != nil || !res.Changed {
		t.Fatalf("%+v %v", res, err)
	}
	if res.RemainAfter != 4*480 || res.ScheduledAfter != 2*480 {
		t.Fatalf("remain=%d sched=%d", res.RemainAfter, res.ScheduledAfter)
	}
	// 11일(도래한 승인 휴가 12일보다 작게)은 거부
	if _, err := s.CorrectYear(uid, "O01", "admin", "너무 작게", 16*480, 11*480); err == nil {
		t.Fatal("하한 미만 통과")
	}
	var futAfter int
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(minutes),0) FROM leave_consumptions WHERE leave_req_id='LR-FUT'`).Scan(&futAfter)
	if futAfter != futBefore {
		t.Fatalf("예정 소비 행이 바뀜 %d → %d", futBefore, futAfter)
	}
	if corrCount(t, s, uid) != 1 {
		t.Fatalf("history %d", corrCount(t, s, uid))
	}
	// 사용을 올려도 예정 분은 선사용으로 바뀌지 않는다(남은 부여만 소비, 모자라면 선사용은 새로 쓴 분만)
	res, err = s.CorrectYear(uid, "O01", "admin", "사용 증가", 16*480, 15*480)
	if err != nil {
		t.Fatal(err)
	}
	if res.AdvanceAfter != 1*480 || res.ScheduledAfter != 2*480 {
		t.Fatalf("adv=%d sched=%d", res.AdvanceAfter, res.ScheduledAfter)
	}
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(minutes),0) FROM leave_consumptions WHERE leave_req_id='LR-FUT'`).Scan(&futAfter)
	if futAfter != futBefore {
		t.Fatalf("예정 소비 행이 바뀜(2) %d → %d", futBefore, futAfter)
	}
}
