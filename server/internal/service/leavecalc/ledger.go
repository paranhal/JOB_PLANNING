package leavecalc

import (
	"errors"
	"sort"
)

var (
	// ErrInsufficientBalance is returned when consume/reserve would go negative.
	ErrInsufficientBalance = errors.New("insufficient leave balance")
	// ErrUnmeasurable is returned when hire date is missing (display "—").
	ErrUnmeasurable = errors.New("leave balance unmeasurable")
	// ErrAbsenceConsent is returned when shortage would become 결근 without consent.
	ErrAbsenceConsent = errors.New("연차 부족분은 결근 처리됩니다. 동의가 필요합니다")
)

// Consumption is an append-only ledger line. Restore uses negative Minutes.
type Consumption struct {
	GrantKey string
	Minutes  int // use/expire >0; restore <0
	Kind     string
}

// GrantRemaining is leftover minutes on one grant as of T.
type GrantRemaining struct {
	Grant     Grant
	Remaining int
	Valid     bool // granted_on ≤ T < expires_on
	Expired   bool // T ≥ expires_on
}

// remainingOnGrant is grant.Minutes minus net consumptions.
func remainingOnGrant(g Grant, cons []Consumption) int {
	left := g.Minutes
	for _, c := range cons {
		if c.GrantKey == g.GrantKey {
			left -= c.Minutes
		}
	}
	return left
}

// grantStatus: valid while granted_on ≤ asOf < expires_on (만료일 당일은 소멸).
func grantStatus(g Grant, asOf string) (valid, expired bool, err error) {
	asOfT, err := parseDate(asOf)
	if err != nil {
		return false, false, err
	}
	granted, err := parseDate(g.GrantedOn)
	if err != nil {
		return false, false, err
	}
	expires, err := parseDate(g.ExpiresOn)
	if err != nil {
		return false, false, err
	}
	if cmpDate(asOfT, granted) < 0 {
		return false, false, nil
	}
	if cmpDate(asOfT, expires) >= 0 {
		return false, true, nil
	}
	return true, false, nil
}

// InspectGrants computes leftover per grant.
func InspectGrants(grants []Grant, cons []Consumption, asOf string) ([]GrantRemaining, error) {
	out := make([]GrantRemaining, 0, len(grants))
	for _, g := range grants {
		valid, expired, err := grantStatus(g, asOf)
		if err != nil {
			return nil, err
		}
		out = append(out, GrantRemaining{
			Grant:     g,
			Remaining: remainingOnGrant(g, cons),
			Valid:     valid,
			Expired:   expired,
		})
	}
	return out, nil
}

func fifoOrder(items []GrantRemaining) []GrantRemaining {
	sorted := append([]GrantRemaining(nil), items...)
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i].Grant, sorted[j].Grant
		if a.ExpiresOn != b.ExpiresOn {
			return a.ExpiresOn < b.ExpiresOn
		}
		if a.GrantedOn != b.GrantedOn {
			return a.GrantedOn < b.GrantedOn
		}
		return a.GrantKey < b.GrantKey
	})
	return sorted
}

// ValidRemainingMinutes is leftover on grants still usable at asOf (before pending).
func ValidRemainingMinutes(grants []Grant, cons []Consumption, asOf string) (int, error) {
	items, err := InspectGrants(grants, cons, asOf)
	if err != nil {
		return 0, err
	}
	sum := 0
	for _, it := range items {
		if it.Valid && it.Remaining > 0 {
			sum += it.Remaining
		}
	}
	return sum, nil
}

// AvailableMinutes = valid remaining − pending reservation. Never below 0.
func AvailableMinutes(grants []Grant, cons []Consumption, pendingMinutes int, asOf string) (int, error) {
	left, err := ValidRemainingMinutes(grants, cons, asOf)
	if err != nil {
		return 0, err
	}
	if pendingMinutes < 0 {
		pendingMinutes = 0
	}
	avail := left - pendingMinutes
	if avail < 0 {
		return 0, nil
	}
	return avail, nil
}

// CanReserve is true when pending+need fits in valid remaining.
func CanReserve(grants []Grant, cons []Consumption, pendingMinutes, need int, asOf string) (bool, error) {
	avail, err := AvailableMinutes(grants, cons, pendingMinutes, asOf)
	if err != nil {
		return false, err
	}
	return need <= avail, nil
}

// ConsumeFIFO allocates need minutes from earliest-expiring valid grants.
func ConsumeFIFO(grants []Grant, cons []Consumption, need int, asOf string) ([]Consumption, error) {
	used, left, err := ConsumeFIFOPartial(grants, cons, need, asOf)
	if err != nil {
		return nil, err
	}
	if left > 0 {
		return nil, ErrInsufficientBalance
	}
	return used, nil
}

// ConsumeFIFOPartial takes what it can. leftover is the shortage (결근 전환 후보).
func ConsumeFIFOPartial(grants []Grant, cons []Consumption, need int, asOf string) ([]Consumption, int, error) {
	if need < 0 {
		return nil, 0, errors.New("consume minutes must be >= 0")
	}
	if need == 0 {
		return nil, 0, nil
	}
	items, err := InspectGrants(grants, cons, asOf)
	if err != nil {
		return nil, 0, err
	}
	var used []Consumption
	left := need
	for _, it := range fifoOrder(items) {
		if left == 0 {
			break
		}
		if !it.Valid || it.Remaining <= 0 {
			continue
		}
		take := it.Remaining
		if take > left {
			take = left
		}
		used = append(used, Consumption{GrantKey: it.Grant.GrantKey, Minutes: take, Kind: KindUse})
		left -= take
	}
	return used, left, nil
}

// SplitNeed splits requested minutes into ledger deduct vs absence (shortage).
func SplitNeed(need, available int) (deduct, absence int) {
	if need < 0 {
		need = 0
	}
	if available < 0 {
		available = 0
	}
	if need <= available {
		return need, 0
	}
	return available, need - available
}

// Restore writes negative use lines (kind=restore) for prior consume lines.
func Restore(uses []Consumption) []Consumption {
	out := make([]Consumption, 0, len(uses))
	for _, u := range uses {
		if u.Minutes == 0 {
			continue
		}
		m := u.Minutes
		if m > 0 {
			m = -m
		}
		out = append(out, Consumption{GrantKey: u.GrantKey, Minutes: m, Kind: KindRestore})
	}
	return out
}

// Expire leftover on grants whose expires_on ≤ asOf. Idempotent if expire lines already exist.
func Expire(grants []Grant, cons []Consumption, asOf string) ([]Consumption, error) {
	items, err := InspectGrants(grants, cons, asOf)
	if err != nil {
		return nil, err
	}
	var out []Consumption
	for _, it := range items {
		if !it.Expired || it.Remaining <= 0 {
			continue
		}
		out = append(out, Consumption{GrantKey: it.Grant.GrantKey, Minutes: it.Remaining, Kind: KindExpire})
	}
	return out, nil
}

// Balance is a computed snapshot. Measurable=false → UI shows "—".
type Balance struct {
	Measurable       bool
	GrantedMinutes   int
	UsedMinutes      int
	ExpiredMinutes   int
	PendingMinutes   int
	AvailableMinutes int // 95-277: 미정산 선사용을 뺀 값이라 음수일 수 있다(표시 「-N일」).
	AdvanceMinutes   int // 95-277: 미정산 선사용 분
	// 95-280: 결재는 끝났지만 휴가 일자가 아직 오지 않은 분(예정). UsedMinutes 에는 넣지 않는다.
	// AvailableMinutes(신청 검증용)는 예정까지 뺀 값이고, RemainMinutes(화면 잔여)는 예정을 되돌린 값이다.
	ScheduledMinutes     int // 95-281: 결재 완료·휴가일 > 오늘(문서에서 직접 센 값)
	ReservedMinutes      int // 95-281: 예약 = 결재 중 + 승인 후 미도래
	ScheduledInLedgerMin int // 95-281: 예정 중 원장 소비에 이미 들어 있는 몫
	RemainMinutes        int
	Grants               []Grant
}

// Evaluate computes grants at T then available after consumptions and pending.
func Evaluate(hireDate, asOf string, policy Policy, cons []Consumption, pendingMinutes int) (Balance, error) {
	gr, err := ComputeGrants(hireDate, asOf, policy)
	if err != nil {
		return Balance{}, err
	}
	if !gr.Measurable {
		return Balance{Measurable: false}, nil
	}
	avail, err := AvailableMinutes(gr.Grants, cons, pendingMinutes, asOf)
	if err != nil {
		return Balance{}, err
	}
	var granted, used, expired int
	items, err := InspectGrants(gr.Grants, cons, asOf)
	if err != nil {
		return Balance{}, err
	}
	for _, it := range items {
		granted += it.Grant.Minutes
	}
	for _, c := range cons {
		switch c.Kind {
		case KindUse:
			used += c.Minutes
		case KindRestore, KindAdvance: // 95-277: 선사용 정산분도 사용으로 본다(미정산분은 잔여에서만 뺀다)
			used += c.Minutes // restore minutes are negative
		case KindExpire:
			expired += c.Minutes
		}
	}
	if used < 0 {
		used = 0
	}
	if pendingMinutes < 0 {
		pendingMinutes = 0
	}
	return Balance{
		Measurable:       true,
		GrantedMinutes:   granted,
		UsedMinutes:      used,
		ExpiredMinutes:   expired,
		PendingMinutes:   pendingMinutes,
		AvailableMinutes: avail,
		Grants:           gr.Grants,
	}, nil
}

// EvaluateLoaded is Balance from already stored grants (회계연도 원장·기초 잔액).
func EvaluateLoaded(grants []Grant, cons []Consumption, pendingMinutes int, asOf string) (Balance, error) {
	if len(grants) == 0 {
		return Balance{Measurable: false}, nil
	}
	avail, err := AvailableMinutes(grants, cons, pendingMinutes, asOf)
	if err != nil {
		return Balance{}, err
	}
	var granted, used, expired int
	items, err := InspectGrants(grants, cons, asOf)
	if err != nil {
		return Balance{}, err
	}
	for _, it := range items {
		granted += it.Grant.Minutes
	}
	for _, c := range cons {
		switch c.Kind {
		case KindUse:
			used += c.Minutes
		case KindRestore, KindAdvance:
			used += c.Minutes
		case KindExpire:
			expired += c.Minutes
		}
	}
	if used < 0 {
		used = 0
	}
	if pendingMinutes < 0 {
		pendingMinutes = 0
	}
	return Balance{
		Measurable:       true,
		GrantedMinutes:   granted,
		UsedMinutes:      used,
		ExpiredMinutes:   expired,
		PendingMinutes:   pendingMinutes,
		AvailableMinutes: avail,
		Grants:           grants,
	}, nil
}

// SplitShortage 95-277: 잔여 부족분을 선택한 방식으로 나눈다. mode 가 비어 있으면 ErrAbsenceConsent.
// 선택은 advance(마이너스·선사용) 또는 absence(결근). 부족이 없으면 mode 는 무시한다.
func SplitShortage(need, available int, mode string) (deduct, absence, advance int, err error) {
	deduct, short := SplitNeed(need, available)
	if short == 0 {
		return deduct, 0, 0, nil
	}
	switch mode {
	case ShortageAdvance:
		return deduct, 0, short, nil
	case ShortageAbsence:
		return deduct, short, 0, nil
	}
	return 0, 0, 0, ErrAbsenceConsent
}

const (
	ShortageAdvance = "advance"
	ShortageAbsence = "absence"
)
