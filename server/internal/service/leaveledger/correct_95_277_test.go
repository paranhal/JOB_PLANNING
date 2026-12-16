package leaveledger

import (
	"strings"
	"testing"
)

// 95-277 B: 부여·사용 일수 수정.
func corrSetup(t *testing.T) (*Service, string) {
	s, uid := testLedger(t)
	rep, err := s.ApplyOpening([]OpeningInput{{UserID: uid, OrgID: "O01", GrantMin: 15 * 480, UsedMin: 3 * 480}}, 2026, map[string]string{uid: "원장"})
	if err != nil || rep.Applied != 1 {
		t.Fatalf("opening %+v %v", rep, err)
	}
	// 승인된 휴가 1일(수정 불가 하한)
	if err := s.ConsumeApproved(s.DB, uid, "LR-1", "2026-06-01", 480); err != nil {
		t.Fatal(err)
	}
	return s, uid
}

func corrCount(t *testing.T, s *Service, uid string) int {
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM leave_corrections WHERE user_id=?`, uid).Scan(&n)
	return n
}

func Test95_277_CorrectGrantOnly(t *testing.T) {
	s, uid := corrSetup(t)
	st, _ := s.CorrectionStateOf(uid)
	if st.GrantMin != 15*480 || st.UsedMin != 4*480 || st.LeaveUsedMin != 480 {
		t.Fatalf("state %+v", st)
	}
	res, err := s.CorrectYear(uid, "O01", "admin", "부여 정정", 20*480, 4*480)
	if err != nil || !res.Changed {
		t.Fatalf("%+v %v", res, err)
	}
	if b := advBal(t, s, uid); b.AvailableMinutes != 16*480 {
		t.Fatalf("remain %d", b.AvailableMinutes)
	}
	if corrCount(t, s, uid) != 1 {
		t.Fatal("history")
	}
	rows, _ := s.Corrections(uid)
	if len(rows) != 1 || rows[0].GrantBefore != "15일" || rows[0].GrantAfter != "20일" || rows[0].Reason != "부여 정정" {
		t.Fatalf("rows %+v", rows)
	}
}

func Test95_277_CorrectUsedOnlyAndBoth(t *testing.T) {
	s, uid := corrSetup(t)
	if _, err := s.CorrectYear(uid, "O01", "admin", "사용 정정", 15*480, 6*480); err != nil {
		t.Fatal(err)
	}
	if b := advBal(t, s, uid); b.AvailableMinutes != 9*480 {
		t.Fatalf("up remain %d", b.AvailableMinutes)
	}
	// 줄이기(승인 휴가 1일 하한 위에서)
	if _, err := s.CorrectYear(uid, "O01", "admin", "다시 정정", 15*480, 2*480); err != nil {
		t.Fatal(err)
	}
	if b := advBal(t, s, uid); b.AvailableMinutes != 13*480 {
		t.Fatalf("down remain %d", b.AvailableMinutes)
	}
	if _, err := s.CorrectYear(uid, "O01", "admin", "둘 다", 10*480, 5*480); err != nil {
		t.Fatal(err)
	}
	if b := advBal(t, s, uid); b.AvailableMinutes != 5*480 || b.GrantedMinutes != 10*480 {
		t.Fatalf("both remain=%d granted=%d", b.AvailableMinutes, b.GrantedMinutes)
	}
	if corrCount(t, s, uid) != 3 {
		t.Fatalf("history %d", corrCount(t, s, uid))
	}
}

func Test95_277_CorrectRejections(t *testing.T) {
	s, uid := corrSetup(t)
	cases := []struct {
		name         string
		reason       string
		g, u         int
		wantContains string
	}{
		{"사유 없음", "  ", 20 * 480, 4 * 480, "사유"},
		{"승인 휴가보다 작게", "x", 15 * 480, 0, "최소"},
		{"0.5일 단위 아님", "x", 15*480 + 100, 4 * 480, "0.5일"},
		{"사용이 부여보다 큼", "x", 3 * 480, 5 * 480, "부여 일수보다"},
	}
	for _, c := range cases {
		_, err := s.CorrectYear(uid, "O01", "admin", c.reason, c.g, c.u)
		if err == nil || !strings.Contains(err.Error(), c.wantContains) {
			t.Fatalf("%s: err=%v", c.name, err)
		}
	}
	if corrCount(t, s, uid) != 0 {
		t.Fatal("거부된 수정이 이력에 남음")
	}
	if b := advBal(t, s, uid); b.AvailableMinutes != 11*480 {
		t.Fatalf("거부 후 잔여 변동 %d", b.AvailableMinutes)
	}
}

func Test95_277_CorrectSameValueNoHistory(t *testing.T) {
	s, uid := corrSetup(t)
	res, err := s.CorrectYear(uid, "O01", "admin", "동일", 15*480, 4*480)
	if err != nil || res.Changed {
		t.Fatalf("%+v %v", res, err)
	}
	if corrCount(t, s, uid) != 0 {
		t.Fatal("같은 값인데 이력 생성")
	}
}

func Test95_277_CorrectGrantIncreaseSettlesAdvance(t *testing.T) {
	s, uid := corrSetup(t)
	// 잔여 11일을 넘겨 13일 선사용
	if err := s.RecordAdvance(s.DB, uid, "LR-ADV", "leave", "", 13*480, uid); err != nil {
		t.Fatal(err)
	}
	b := advBal(t, s, uid)
	if b.AvailableMinutes > 0 {
		t.Fatalf("setup: %d", b.AvailableMinutes)
	}
	before := b.AvailableMinutes
	st, _ := s.CorrectionStateOf(uid) // 정산된 선사용도 사용분이라 하한에 들어간다
	if _, err := s.CorrectYear(uid, "O01", "admin", "부여 확대", 20*480, st.UsedMin); err != nil {
		t.Fatal(err)
	}
	after := advBal(t, s, uid)
	if after.AvailableMinutes != before+5*480 {
		t.Fatalf("before=%d after=%d", before, after.AvailableMinutes)
	}
}
