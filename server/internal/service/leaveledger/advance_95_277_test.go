package leaveledger

import (
	"strings"
	"testing"

	"customer-support/internal/service/leavecalc"
)

// 95-277 A: 선사용(마이너스) — 기록·음수 잔여·자동 정산·취소 되돌림·반일 단위.

func advBal(t *testing.T, s *Service, uid string) leavecalc.Balance {
	t.Helper()
	b, err := s.Balance(uid, "2026-06-01")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// 연차 15일을 모두 쓴 직원.
func advSetup(t *testing.T) (*Service, string) {
	s, uid := testLedger(t)
	if err := s.Enable(uid, "O01", "2026-01-01"); err != nil {
		t.Fatal(err)
	}
	if err := s.ConsumeApproved(s.DB, uid, "LR-ALL", "2026-06-01", 15*480); err != nil {
		t.Fatal(err)
	}
	return s, uid
}

func Test95_277_AdvanceMakesRemainNegative(t *testing.T) {
	s, uid := advSetup(t)
	// 선택 없음 → 기존과 같은 동의 오류
	if _, _, _, err := s.PlanDeduction(s.DB, uid, leavecalc.TypeAnnual, 2*480, "2026-06-01", ""); err != leavecalc.ErrAbsenceConsent {
		t.Fatalf("no mode err=%v", err)
	}
	d, a, adv, err := s.PlanDeduction(s.DB, uid, leavecalc.TypeAnnual, 2*480, "2026-06-01", "advance")
	if err != nil || d != 0 || a != 0 || adv != 960 {
		t.Fatalf("advance split d=%d a=%d adv=%d err=%v", d, a, adv, err)
	}
	if err := s.RecordAdvance(s.DB, uid, "LR-ADV", "leave", "", adv, uid); err != nil {
		t.Fatal(err)
	}
	b := advBal(t, s, uid)
	if b.AvailableMinutes != -960 || leavecalc.FormatDays(b.AvailableMinutes) != "-2일" {
		t.Fatalf("remain %d", b.AvailableMinutes)
	}
	sn, _ := s.Snapshot(uid, "2026-06-01")
	if sn.RemainLabel != "-2일" || !sn.RemainNegative {
		t.Fatalf("snapshot %q neg=%v", sn.RemainLabel, sn.RemainNegative)
	}
	// 이미 음수인 상태에서 새 신청은 전부 부족분
	d, a, adv, err = s.PlanDeduction(s.DB, uid, leavecalc.TypeAnnual, 480, "2026-06-01", "absence")
	if err != nil || d != 0 || a != 480 || adv != 0 {
		t.Fatalf("absence on negative d=%d a=%d adv=%d err=%v", d, a, adv, err)
	}
}

func Test95_277_HalfDayAdvance(t *testing.T) {
	s, uid := advSetup(t)
	_, _, adv, err := s.PlanDeduction(s.DB, uid, leavecalc.TypeAnnual, 240, "2026-06-01", "advance")
	if err != nil || adv != 240 {
		t.Fatalf("adv=%d err=%v", adv, err)
	}
	if err := s.RecordAdvance(s.DB, uid, "LR-H", "leave", "", adv, uid); err != nil {
		t.Fatal(err)
	}
	if got := leavecalc.FormatDays(advBal(t, s, uid).AvailableMinutes); got != "-0.5일" {
		t.Fatalf("label %s", got)
	}
}

func Test95_277_AutoSettleOnNewGrantAndNoDoubleCount(t *testing.T) {
	s, uid := advSetup(t)
	if err := s.RecordAdvance(s.DB, uid, "LR-ADV", "leave", "", 960, uid); err != nil {
		t.Fatal(err)
	}
	// 새 부여(수동 +3일) → 같은 트랜잭션에서 2일 정산, 1일 남는다
	if err := s.Adjust(uid, "admin", "추가 부여", "", 3*480, ""); err != nil {
		t.Fatal(err)
	}
	b := advBal(t, s, uid)
	if b.AvailableMinutes != 480 || b.AdvanceMinutes != 0 {
		t.Fatalf("after settle remain=%d adv=%d", b.AvailableMinutes, b.AdvanceMinutes)
	}
	var settled int
	_ = s.DB.QueryRow(`SELECT settled_minutes FROM leave_advances WHERE leave_req_id='LR-ADV'`).Scan(&settled)
	if settled != 960 {
		t.Fatalf("settled %d", settled)
	}
	// 다시 계산해도(이중 계산 방지) 같다
	if err := s.EnsureFiscalGrants(s.DB, uid, "2026-06-01"); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.SettleAdvances(s.DB, uid, ""); n != 0 {
		t.Fatalf("resettle %d", n)
	}
	if advBal(t, s, uid).AvailableMinutes != 480 {
		t.Fatal("double counted")
	}
}

func Test95_277_PartialSettleOldestFirst(t *testing.T) {
	s, uid := advSetup(t)
	if err := s.RecordAdvance(s.DB, uid, "LR-A1", "leave", "", 480, uid); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordAdvance(s.DB, uid, "LR-A2", "leave", "", 480, uid); err != nil {
		t.Fatal(err)
	}
	if err := s.Adjust(uid, "admin", "부분 부여", "", 480, ""); err != nil {
		t.Fatal(err)
	}
	var s1, s2 int
	_ = s.DB.QueryRow(`SELECT settled_minutes FROM leave_advances WHERE leave_req_id='LR-A1'`).Scan(&s1)
	_ = s.DB.QueryRow(`SELECT settled_minutes FROM leave_advances WHERE leave_req_id='LR-A2'`).Scan(&s2)
	if s1 != 480 || s2 != 0 {
		t.Fatalf("oldest first s1=%d s2=%d", s1, s2)
	}
	if advBal(t, s, uid).AvailableMinutes != -480 {
		t.Fatalf("remain %d", advBal(t, s, uid).AvailableMinutes)
	}
}

func Test95_277_CancelRollsBackAdvanceAndSettlement(t *testing.T) {
	s, uid := advSetup(t)
	if err := s.RecordAdvance(s.DB, uid, "LR-ADV", "leave", "", 960, uid); err != nil {
		t.Fatal(err)
	}
	if err := s.Adjust(uid, "admin", "추가 부여", "", 3*480, ""); err != nil {
		t.Fatal(err)
	}
	// 정산된 선사용 문서를 취소하면 선사용은 사라지고 정산에 쓴 부여분이 돌아온다 → 부여 3일 그대로
	if _, err := s.RestoreApprovedExpired(s.DB, uid, "LR-ADV"); err != nil {
		t.Fatal(err)
	}
	if got := advBal(t, s, uid).AvailableMinutes; got != 3*480 {
		t.Fatalf("after cancel remain %d", got)
	}
	var st string
	_ = s.DB.QueryRow(`SELECT status FROM leave_advances WHERE leave_req_id='LR-ADV'`).Scan(&st)
	if st != "cancelled" {
		t.Fatalf("status %s", st)
	}
	// 미정산 상태에서 취소해도 잔여가 원래대로
	s2, uid2 := advSetup(t)
	_ = s2.RecordAdvance(s2.DB, uid2, "LR-X", "leave", "", 480, uid2)
	if advBal(t, s2, uid2).AvailableMinutes != -480 {
		t.Fatal("setup")
	}
	if _, err := s2.RestoreApprovedExpired(s2.DB, uid2, "LR-X"); err != nil {
		t.Fatal(err)
	}
	if advBal(t, s2, uid2).AvailableMinutes != 0 {
		t.Fatalf("unsettled cancel remain %d", advBal(t, s2, uid2).AvailableMinutes)
	}
}

func Test95_277_ManualNegativeAdjustBeyondBalanceRecordsAdvance(t *testing.T) {
	s, uid := testLedger(t)
	if err := s.Enable(uid, "O01", "2026-01-01"); err != nil {
		t.Fatal(err)
	}
	if err := s.Adjust(uid, "admin", "", "", -480, ""); err == nil {
		t.Fatal("사유 없이 통과")
	}
	// 15일 잔여에서 17일 차감 → 15일 소비 + 2일 선사용
	if err := s.Adjust(uid, "admin", "과다 사용 정정", "", -17*480, ""); err != nil {
		t.Fatalf("over-adjust: %v", err)
	}
	b := advBal(t, s, uid)
	if b.AvailableMinutes != -960 || b.AdvanceMinutes != 960 {
		t.Fatalf("remain=%d adv=%d", b.AvailableMinutes, b.AdvanceMinutes)
	}
	var src string
	_ = s.DB.QueryRow(`SELECT source FROM leave_advances WHERE user_id=?`, uid).Scan(&src)
	if src != "adjust" {
		t.Fatalf("source %q", src)
	}
}

func Test95_277_OpeningGrantSettlesAdvance(t *testing.T) {
	s, uid := testLedger(t)
	if err := s.AddOpeningOn(s.DB, uid, "2026-01-01", "2026-12-31", 1*480, "1", "초기"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordAdvance(s.DB, uid, "LR-O", "leave", "", 480, uid); err != nil {
		t.Fatal(err)
	}
	// 부여가 1일 있으므로 기록 즉시 정산 → 잔여 0
	if got := advBal(t, s, uid).AvailableMinutes; got != 0 {
		t.Fatalf("remain %d", got)
	}
	if !strings.Contains(leavecalc.FormatDays(-480), "-") {
		t.Fatal("label")
	}
}
