package leaveledger

import (
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"customer-support/internal/service/leavecalc"
)

// 95-277 B: 관리자가 올해 부여·사용 일수를 직접 고친다.
// 부여는 OPEN:<uid>:1(없으면 올해 만료 부여 중 가장 이른 행)의 minutes 를 바꾸고,
// 사용은 OPEN-USED:<uid>:<year> 소비를 차감/되돌림 줄로 늘이거나 줄인다. 승인된 휴가가 쓴 분은 건드리지 않는다.

var ErrCorrectInvalid = errors.New("수정 값이 올바르지 않습니다")

const halfDay = leavecalc.DefaultWorkMinutesPerDay / 2

// CorrectionState 수정 화면용 현재 값.
type CorrectionState struct {
	Year           int
	GrantMin       int // 올해 만료 부여 합
	UsedMin        int // 사용 합(use+restore+advance, 승인 휴가 포함)
	LeaveUsedMin   int // 그중 승인된 휴가가 쓴 분(수정 불가 하한)
	PendingMin     int
	TargetGrantKey string
}

func (s *Service) correctionState(q execer, userID string, year int) (CorrectionState, string, error) {
	st := CorrectionState{Year: year}
	end := fmt.Sprintf("%d-12-31", year)
	var targetID string
	err := q.QueryRow(`SELECT grant_id, grant_key FROM leave_grants WHERE user_id=? AND grant_key=?`,
		userID, fmt.Sprintf("OPEN:%s:1", userID)).Scan(&targetID, &st.TargetGrantKey)
	if err != nil {
		if e := q.QueryRow(`SELECT grant_id, grant_key FROM leave_grants WHERE user_id=? AND expires_on=?
			ORDER BY granted_on, created_at LIMIT 1`, userID, end).Scan(&targetID, &st.TargetGrantKey); e != nil {
			return st, "", fmt.Errorf("올해 부여 내역이 없습니다. 기초 잔액을 먼저 등록하세요")
		}
	}
	_ = q.QueryRow(`SELECT COALESCE(SUM(minutes),0) FROM leave_grants WHERE user_id=? AND expires_on=?`, userID, end).Scan(&st.GrantMin)
	_ = q.QueryRow(`SELECT COALESCE(SUM(c.minutes),0) FROM leave_consumptions c JOIN leave_grants g ON g.grant_id=c.grant_id
		WHERE g.user_id=? AND g.expires_on=? AND c.kind IN (?,?,?)`, userID, end,
		leavecalc.KindUse, leavecalc.KindRestore, leavecalc.KindAdvance).Scan(&st.UsedMin)
	openReq := fmt.Sprintf("OPEN-USED:%s:%d", userID, year)
	var openUsed int
	_ = q.QueryRow(`SELECT COALESCE(SUM(c.minutes),0) FROM leave_consumptions c JOIN leave_grants g ON g.grant_id=c.grant_id
		WHERE g.user_id=? AND g.expires_on=? AND c.leave_req_id=? AND c.kind IN (?,?)`, userID, end, openReq,
		leavecalc.KindUse, leavecalc.KindRestore).Scan(&openUsed)
	st.LeaveUsedMin = st.UsedMin - openUsed
	if st.LeaveUsedMin < 0 {
		st.LeaveUsedMin = 0
	}
	pend, _ := s.pendingMinutes(q, userID, "")
	st.PendingMin = pend
	return st, targetID, nil
}

// CorrectionState 화면 표시용.
func (s *Service) CorrectionStateOf(userID string) (CorrectionState, error) {
	st, _, err := s.correctionState(s.DB, userID, s.now().Year())
	return st, err
}

// CorrectionResult 수정 결과.
type CorrectionResult struct {
	Changed                 bool
	BeforeGrant, AfterGrant int
	BeforeUsed, AfterUsed   int
	RemainAfter             int
}

// CorrectYear 올해 부여 일수·사용 일수를 수정한다. 사유 필수, 0.5일 단위, 한 트랜잭션.
// 같은 값이면 아무것도 쓰지 않는다(이력 없음).
func (s *Service) CorrectYear(userID, orgID, actorID, reason string, grantMin, usedMin int) (CorrectionResult, error) {
	var res CorrectionResult
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return res, fmt.Errorf("사유를 입력하세요")
	}
	if grantMin < 0 || usedMin < 0 {
		return res, fmt.Errorf("일수는 0 이상이어야 합니다")
	}
	if grantMin%halfDay != 0 || usedMin%halfDay != 0 {
		return res, fmt.Errorf("0.5일 단위로 입력하세요")
	}
	if usedMin > grantMin {
		return res, fmt.Errorf("사용 일수는 부여 일수보다 클 수 없습니다")
	}
	year := s.now().Year()
	tx, err := s.DB.Begin()
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.EnsureFiscalGrants(tx, userID, s.asOf()); err != nil {
		return res, err
	}
	st, targetID, err := s.correctionState(tx, userID, year)
	if err != nil {
		return res, err
	}
	res.BeforeGrant, res.BeforeUsed = st.GrantMin, st.UsedMin
	res.AfterGrant, res.AfterUsed = grantMin, usedMin
	if grantMin == st.GrantMin && usedMin == st.UsedMin {
		return res, nil // 같은 값 — 이력 없음
	}
	if usedMin < st.LeaveUsedMin {
		return res, fmt.Errorf("사용 일수는 승인된 휴가 사용분 %s보다 작게 수정할 수 없습니다(최소 %s)",
			leavecalc.FormatDays(st.LeaveUsedMin), leavecalc.FormatDays(st.LeaveUsedMin))
	}
	start := fmt.Sprintf("%d-01-01", year)
	end := fmt.Sprintf("%d-12-31", year)
	openReq := fmt.Sprintf("OPEN-USED:%s:%d", userID, year)

	setGrant := func() error {
		var targetMin int
		if err := tx.QueryRow(`SELECT minutes FROM leave_grants WHERE grant_id=?`, targetID).Scan(&targetMin); err != nil {
			return err
		}
		nm := targetMin + (grantMin - st.GrantMin)
		if nm < 0 {
			return fmt.Errorf("부여 일수를 이만큼 줄일 수 없습니다(다른 부여분이 있어 대상 부여가 음수가 됩니다)")
		}
		_, err := tx.Exec(`UPDATE leave_grants SET minutes=? WHERE grant_id=?`, nm, targetID)
		return err
	}
	setUsed := func() error {
		delta := usedMin - st.UsedMin
		if delta > 0 {
			return s.ConsumeApproved(tx, userID, openReq, start, delta)
		}
		if delta < 0 {
			return s.restoreOpenUsed(tx, userID, openReq, end, -delta)
		}
		return nil
	}
	steps := []func() error{setGrant, setUsed}
	if grantMin < st.GrantMin { // 줄일 때는 사용을 먼저 낮춰 상한 위반을 피한다
		steps = []func() error{setUsed, setGrant}
	}
	for _, f := range steps {
		if err := f(); err != nil {
			return res, err
		}
	}
	// 부여분마다 소비 합이 부여를 넘지 않는지 확인한다.
	var over int
	_ = tx.QueryRow(`SELECT COUNT(*) FROM leave_grants g WHERE g.user_id=? AND
		(SELECT COALESCE(SUM(minutes),0) FROM leave_consumptions WHERE grant_id=g.grant_id AND kind IN (?,?,?)) > g.minutes`,
		userID, leavecalc.KindUse, leavecalc.KindRestore, leavecalc.KindAdvance).Scan(&over)
	if over > 0 {
		return res, fmt.Errorf("승인된 휴가가 이미 쓴 분보다 부여 일수를 작게 수정할 수 없습니다(최소 %s)", leavecalc.FormatDays(st.UsedMin))
	}
	if _, err := s.SettleAdvances(tx, userID, start); err != nil {
		return res, err
	}
	id := "LX-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := tx.Exec(`INSERT INTO leave_corrections(corr_id, user_id, org_id, year, before_grant_min, after_grant_min,
		before_used_min, after_used_min, reason, created_by) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		id, userID, orgID, year, st.GrantMin, grantMin, st.UsedMin, usedMin, reason, actorID); err != nil {
		return res, err
	}
	bal, err := s.BalanceOn(tx, userID, s.asOf())
	if err == nil {
		res.RemainAfter = bal.AvailableMinutes
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	res.Changed = true
	return res, nil
}

// restoreOpenUsed OPEN-USED 소비를 되돌림 줄(음수 restore)로 줄인다. 되돌릴 수 있는 만큼만(그 이상이면 오류).
func (s *Service) restoreOpenUsed(q execer, userID, req, end string, minutes int) error {
	rows, err := q.Query(`SELECT c.grant_id, COALESCE(SUM(c.minutes),0) FROM leave_consumptions c JOIN leave_grants g ON g.grant_id=c.grant_id
		WHERE g.user_id=? AND g.expires_on=? AND c.leave_req_id=? AND c.kind IN (?,?) GROUP BY c.grant_id HAVING SUM(c.minutes)>0`,
		userID, end, req, leavecalc.KindUse, leavecalc.KindRestore)
	if err != nil {
		return err
	}
	type row struct {
		gid string
		min int
	}
	var list []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.gid, &r.min); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	rows.Close()
	left := minutes
	for _, r := range list {
		if left == 0 {
			break
		}
		take := r.min
		if take > left {
			take = left
		}
		cid := "LC-" + strings.ReplaceAll(uuid.NewString(), "-", "")
		if _, err := q.Exec(`INSERT INTO leave_consumptions(cons_id, user_id, grant_id, leave_req_id, minutes, kind)
			VALUES (?,?,?,?,?,?)`, cid, userID, r.gid, req, -take, leavecalc.KindRestore); err != nil {
			return err
		}
		left -= take
	}
	if left > 0 {
		return fmt.Errorf("사용 일수를 이만큼 줄일 수 없습니다(수정으로 줄일 수 있는 기존 사용분이 부족합니다)")
	}
	return nil
}

// CorrectionRow 수정 이력 한 줄.
type CorrectionRow struct {
	CorrID, UserID, Name, Year string
	GrantBefore, GrantAfter    string
	UsedBefore, UsedAfter      string
	Reason, By, At             string
}

// Corrections 직원의 수정 이력(최신순). userID 가 비면 빈 결과.
func (s *Service) Corrections(userID string) ([]CorrectionRow, error) {
	rows, err := s.DB.Query(`SELECT c.corr_id, c.user_id, COALESCE(u.full_name,''), c.year, c.before_grant_min, c.after_grant_min,
		c.before_used_min, c.after_used_min, c.reason, COALESCE(NULLIF(a.full_name,''),c.created_by), c.created_at
		FROM leave_corrections c LEFT JOIN users u ON u.user_id=c.user_id LEFT JOIN users a ON a.user_id=c.created_by
		WHERE c.user_id=? ORDER BY c.created_at DESC, c.rowid DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CorrectionRow
	for rows.Next() {
		var r CorrectionRow
		var y, gb, ga, ub, ua int
		if err := rows.Scan(&r.CorrID, &r.UserID, &r.Name, &y, &gb, &ga, &ub, &ua, &r.Reason, &r.By, &r.At); err != nil {
			return nil, err
		}
		r.Year = fmt.Sprint(y)
		r.GrantBefore, r.GrantAfter = leavecalc.FormatDays(gb), leavecalc.FormatDays(ga)
		r.UsedBefore, r.UsedAfter = leavecalc.FormatDays(ub), leavecalc.FormatDays(ua)
		out = append(out, r)
	}
	return out, rows.Err()
}
