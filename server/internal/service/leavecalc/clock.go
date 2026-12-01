package leavecalc

import "fmt"

// 근무·점심. 반차 4시간은 점심을 건너뛴다.
const (
	WorkStart  = 9 * 60
	WorkEnd    = 18 * 60
	LunchStart = 12 * 60
	LunchEnd   = 13 * 60
	HalfLatest = 14 * 60
)

// 95-234: 반차 고정 시각(폼·미리보기·근태허가원·일일 업무 시간 환산이 모두 이 값을 쓴다).
// 오전 반차 09:00~14:00(점심 1시간 포함, 실근무 4시간), 오후 반차 14:00~18:00.
const (
	HalfAMStart = "09:00"
	HalfAMEnd   = "14:00"
	HalfPMStart = "14:00"
	HalfPMEnd   = "18:00"
)

// HalfTimes 오전(am)·오후(pm) 반차의 고정 시작·종료. 알 수 없는 값이면 ok=false.
func HalfTimes(part string) (start, end string, ok bool) {
	switch part {
	case "am":
		return HalfAMStart, HalfAMEnd, true
	case "pm":
		return HalfPMStart, HalfPMEnd, true
	}
	return "", "", false
}

// Format12h 24시간 HH:MM → 「오전 09:00」·「오후 02:00」 표시용.
func Format12h(hhmm string) string {
	m, err := parseHHMM(hhmm)
	if err != nil {
		return hhmm
	}
	h := m / 60
	ap := "오전"
	if h >= 12 {
		ap = "오후"
	}
	h12 := h % 12
	if h12 == 0 {
		h12 = 12
	}
	return fmt.Sprintf("%s %02d:%02d", ap, h12, m%60)
}

func FormatHHMM(min int) string {
	if min < 0 {
		min = 0
	}
	return fmt.Sprintf("%02d:%02d", min/60, min%60)
}

func overlapMin(a0, a1, b0, b1 int) int {
	lo, hi := a0, a1
	if b0 > lo {
		lo = b0
	}
	if b1 < hi {
		hi = b1
	}
	if hi <= lo {
		return 0
	}
	return hi - lo
}

// ClockWorkMinutes is on-the-clock minutes minus 12:00~13:00 overlap.
func ClockWorkMinutes(startHHMM, endHHMM string) (int, error) {
	s, err := parseHHMM(startHHMM)
	if err != nil {
		return 0, err
	}
	e, err := parseHHMM(endHHMM)
	if err != nil {
		return 0, err
	}
	if e <= s {
		return 0, fmt.Errorf("end time must be after start")
	}
	return (e - s) - overlapMin(s, e, LunchStart, LunchEnd), nil
}

func addWorkMinutes(start, need int) int {
	t := start
	left := need
	for left > 0 {
		if t >= LunchStart && t < LunchEnd {
			t = LunchEnd
			continue
		}
		t++
		left--
	}
	return t
}

// ResolveHalf 시작 시각 → 보정된 시작·종료·오전/오후. end_time·half_part는 서버가 확정한다.
func ResolveHalf(startHHMM string) (start, end, part string, err error) {
	s, err := parseHHMM(startHHMM)
	if err != nil {
		return "", "", "", fmt.Errorf("반차 시작 시각을 입력하세요")
	}
	if s >= LunchStart && s < LunchEnd {
		s = LunchEnd
	}
	if s < WorkStart || s > HalfLatest {
		return "", "", "", fmt.Errorf("반차 시작은 09:00~14:00 입니다")
	}
	endMin := addWorkMinutes(s, DefaultHalfDayMinutes)
	if endMin > WorkEnd {
		return "", "", "", fmt.Errorf("반차 종료가 근무 시간을 넘습니다")
	}
	part = "am"
	if s >= LunchEnd {
		part = "pm"
	}
	return FormatHHMM(s), FormatHHMM(endMin), part, nil
}
