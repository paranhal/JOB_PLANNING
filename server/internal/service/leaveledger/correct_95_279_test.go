package leaveledger

import (
	"errors"
	"strings"
	"testing"

	"customer-support/internal/service/leavecalc"
)

// 95-279: 부여·사용 수정에서 마이너스(선사용) 허용.

func c279Setup(t *testing.T, grant, used int) (*Service, string) {
	s, uid := testLedger(t)
	rep, err := s.ApplyOpening([]OpeningInput{{UserID: uid, OrgID: "O01", GrantMin: grant * 480, UsedMin: used * 480}}, 2026, map[string]string{uid: "원장"})
	if err != nil || rep.Applied != 1 {
		t.Fatalf("opening %+v %v", rep, err)
	}
	return s, uid
}

func remain279(t *testing.T, s *Service, uid string) int {
	b, err := s.Balance(uid, "2026-06-01")
	if err != nil {
		t.Fatal(err)
	}
	return b.AvailableMinutes
}

func Test95_279_UsedOverGrantBecomesAdvance(t *testing.T) {
	s, uid := c279Setup(t, 16, 14)
	res, err := s.CorrectYear(uid, "O01", "admin", "사용 정정", 16*480, 18*480)
	if err != nil || !res.Changed {
		t.Fatalf("%+v %v", res, err)
	}
	if res.RemainAfter != -2*480 || res.AdvanceAfter != 2*480 {
		t.Fatalf("remain=%d adv=%d", res.RemainAfter, res.AdvanceAfter)
	}
	if got := remain279(t, s, uid); got != -960 || leavecalc.FormatDays(got) != "-2일" {
		t.Fatalf("remain %d", got)
	}
	st, _ := s.CorrectionStateOf(uid)
	if st.UsedMin != 18*480 || st.GrantMin != 16*480 {
		t.Fatalf("state %+v", st)
	}
	rows, _ := s.Corrections(uid)
	if len(rows) != 1 || rows[0].AdvanceLabel != "선사용 2일 포함" || rows[0].UsedAfter != "18일" {
		t.Fatalf("history %+v", rows)
	}
	var src, note string
	_ = s.DB.QueryRow(`SELECT source, note FROM leave_advances WHERE user_id=?`, uid).Scan(&src, &note)
	if src != "correction" || !strings.Contains(note, "사용 정정") {
		t.Fatalf("advance %q %q", src, note)
	}
}

func Test95_279_ReduceUsedCutsAdvanceFirst(t *testing.T) {
	s, uid := c279Setup(t, 16, 14)
	if _, err := s.CorrectYear(uid, "O01", "admin", "늘림", 16*480, 18*480); err != nil {
		t.Fatal(err)
	}
	// 18 → 15: 선사용 2일 전부 + 소비 1일 되돌림 → 잔여 1일
	res, err := s.CorrectYear(uid, "O01", "admin", "줄임", 16*480, 15*480)
	if err != nil || res.RemainAfter != 480 || res.AdvanceAfter != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if remain279(t, s, uid) != 480 {
		t.Fatal("remain")
	}
	// 15 → 17: 다시 선사용 1일
	res, err = s.CorrectYear(uid, "O01", "admin", "다시", 16*480, 17*480)
	if err != nil || res.RemainAfter != -480 {
		t.Fatalf("%+v %v", res, err)
	}
}

func Test95_279_GrantIncreaseAutoSettles(t *testing.T) {
	s, uid := c279Setup(t, 16, 14)
	if _, err := s.CorrectYear(uid, "O01", "admin", "늘림", 16*480, 18*480); err != nil {
		t.Fatal(err)
	}
	// 부여 16 → 20: 선사용 2일 정산, 잔여 2일
	res, err := s.CorrectYear(uid, "O01", "admin", "부여 확대", 20*480, 18*480)
	if err != nil || res.RemainAfter != 2*480 || res.AdvanceAfter != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	// 정산된 뒤 사용을 14로 줄이면 정산분이 되돌아간다
	res, err = s.CorrectYear(uid, "O01", "admin", "사용 줄임", 20*480, 14*480)
	if err != nil || res.RemainAfter != 6*480 {
		t.Fatalf("%+v %v", res, err)
	}
}

func Test95_279_GrantReduceConvertsToAdvanceAndProtectsLeave(t *testing.T) {
	s, uid := c279Setup(t, 16, 14)
	// 부여 16 → 10, 사용 14 유지: 소비가 부여를 넘는 4일은 선사용 전환
	res, err := s.CorrectYear(uid, "O01", "admin", "부여 축소", 10*480, 14*480)
	if err != nil || res.RemainAfter != -4*480 || res.AdvanceAfter != 4*480 {
		t.Fatalf("%+v %v", res, err)
	}
	// 승인 휴가 소비(3일)가 있으면 그 아래로는 못 줄인다
	s2, uid2 := c279Setup(t, 16, 4)
	if err := s2.ConsumeApproved(s2.DB, uid2, "LR-1", "2026-06-01", 3*480); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.CorrectYear(uid2, "O01", "admin", "너무 작게", 16*480, 2*480); err == nil || !strings.Contains(err.Error(), "최소 3일") {
		t.Fatalf("하한 거부: %v", err)
	}
	// 부여를 승인 휴가 소비 밑으로 줄이는 것도 거부(한글)
	if _, err := s2.CorrectYear(uid2, "O01", "admin", "부여 너무 작게", 1*480, 7*480); err == nil || errors.Is(err, leavecalc.ErrInsufficientBalance) || !strings.Contains(err.Error(), "부여") {
		t.Fatalf("부여 하한 거부: %v", err)
	}
}

func Test95_279_ValidationAndSameValue(t *testing.T) {
	s, uid := c279Setup(t, 16, 14)
	if _, err := s.CorrectYear(uid, "O01", "admin", " ", 16*480, 18*480); err == nil || !strings.Contains(err.Error(), "사유") {
		t.Fatalf("사유: %v", err)
	}
	if _, err := s.CorrectYear(uid, "O01", "admin", "x", 16*480, 18*480+100); err == nil || !strings.Contains(err.Error(), "0.5일") {
		t.Fatalf("0.5: %v", err)
	}
	res, err := s.CorrectYear(uid, "O01", "admin", "같은 값", 16*480, 14*480)
	if err != nil || res.Changed {
		t.Fatalf("same %+v %v", res, err)
	}
	// 마이너스 상태에서 같은 값 재저장도 이력 없음
	if _, err := s.CorrectYear(uid, "O01", "admin", "늘림", 16*480, 18*480); err != nil {
		t.Fatal(err)
	}
	if res, _ := s.CorrectYear(uid, "O01", "admin", "같은 값", 16*480, 18*480); res.Changed {
		t.Fatal("마이너스 같은 값 재저장에 이력")
	}
	if corrCount(t, s, uid) != 1 {
		t.Fatalf("history %d", corrCount(t, s, uid))
	}
}

func Test95_279_OpeningUsedOverGrant(t *testing.T) {
	s, uid := c279Setup(t, 5, 7)
	if got := remain279(t, s, uid); got != -2*480 {
		t.Fatalf("remain %d", got)
	}
	// 초기 입력 선사용은 수정으로 줄일 수 있다
	res, err := s.CorrectYear(uid, "O01", "admin", "정정", 5*480, 5*480)
	if err != nil || res.RemainAfter != 0 {
		t.Fatalf("%+v %v", res, err)
	}
}
