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
// 사용 일수 = 소비(use·restore·정산된 선사용) + 미정산 선사용. 선사용은 정산 전에는 소비가 아니고 정산되면 소비로 넘어가므로 두 번 세지 않는다.
type CorrectionState struct {
	Year              int
	GrantMin          int // 올해 만료 부여 합
	UsedMin           int // 사용 합(승인 휴가·선사용 포함)
	LeaveUsedMin      int // 수정으로 줄일 수 없는 하한(승인 휴가 소비 + 휴가·조정에서 생긴 선사용)
	AdvanceMin        int // 미정산 선사용 전체
	ScheduledMin      int // 95-280: 결재는 끝났지만 일자가 아직 오지 않은 승인 휴가 분(사용 일수에 넣지 않는다)
	PendingMin        int
	TargetGrantKey    string
	scheduledInLedger int // 95-281: 예정 중 원장 소비에 들어 있는 몫
	openUsedMin       int // OPEN-USED 소비
	editAdvCons       int // 수정·초기 입력 선사용 중 정산되어 소비로 넘어간 분
	editAdvUnsettle   int // 수정·초기 입력 선사용 중 미정산 분
}

// 수정으로 고칠 수 있는 선사용의 출처.
const editableAdvanceSources = `('correction','opening')`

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
	var consUsed int
	_ = q.QueryRow(`SELECT COALESCE(SUM(minutes),0) FROM leave_grants WHERE user_id=? AND expires_on=?`, userID, end).Scan(&st.GrantMin)
	_ = q.QueryRow(`SELECT COALESCE(SUM(c.minutes),0) FROM leave_consumptions c JOIN leave_grants g ON g.grant_id=c.grant_id
		WHERE g.user_id=? AND g.expires_on=? AND c.kind IN (?,?,?)`, userID, end,
		leavecalc.KindUse, leavecalc.KindRestore, leavecalc.KindAdvance).Scan(&consUsed)
	openReq := fmt.Sprintf("OPEN-USED:%s:%d", userID, year)
	_ = q.QueryRow(`SELECT COALESCE(SUM(c.minutes),0) FROM leave_consumptions c JOIN leave_grants g ON g.grant_id=c.grant_id
		WHERE g.user_id=? AND g.expires_on=? AND c.leave_req_id=? AND c.kind IN (?,?)`, userID, end, openReq,
		leavecalc.KindUse, leavecalc.KindRestore).Scan(&st.openUsedMin)
	_ = q.QueryRow(`SELECT COALESCE(SUM(c.minutes),0) FROM leave_consumptions c JOIN leave_grants g ON g.grant_id=c.grant_id
		JOIN leave_advances a ON c.leave_req_id='ADV:'||a.advance_id
		WHERE g.user_id=? AND g.expires_on=? AND c.kind=? AND a.source IN `+editableAdvanceSources,
		userID, end, leavecalc.KindAdvance).Scan(&st.editAdvCons)
	_ = q.QueryRow(`SELECT COALESCE(SUM(minutes-settled_minutes),0) FROM leave_advances WHERE user_id=? AND status='open' AND source IN `+editableAdvanceSources, userID).Scan(&st.editAdvUnsettle)
	st.AdvanceMin, _ = s.AdvanceOutstanding(q, userID)
	// 95-280: 도래하지 않은 승인 휴가(예정)는 사용 일수가 아니다. 소비 행은 그대로 두고 조회 때만 뺀다.
	// 95-281: 예정은 문서에서 직접 센 값(ScheduledMin = 예약 표시), 사용에서 빼는 것은 그중 이미 원장 소비에 들어간 몫(InLedger)이다.
	if sp, err := s.ScheduledSplitOf(q, userID, s.asOf(), ""); err == nil {
		st.ScheduledMin = sp.Direct
		st.scheduledInLedger = sp.InLedger
	}
	st.UsedMin = consUsed + st.AdvanceMin - st.scheduledInLedger
	if st.UsedMin < 0 {
		st.UsedMin = 0
	}
	st.LeaveUsedMin = st.UsedMin - st.openUsedMin - st.editAdvCons - st.editAdvUnsettle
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
	RemainAfter             int // 음수 가능(선사용)
	AdvanceAfter            int // 수정 후 미정산 선사용
	ScheduledAfter          int // 수정 후 예정(사용 일수에 미포함)
}

// CorrectYear 올해 부여 일수·사용 일수를 수정한다. 사유 필수, 0.5일 단위, 한 트랜잭션.
// 사용이 부여보다 커도 된다 — 잔여를 넘는 사용은 선사용(마이너스)으로 기록한다.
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
		return res, fmt.Errorf("사용 일수는 이미 지난 승인 휴가·조정의 사용분 %s보다 작게 수정할 수 없습니다(최소 %s)",
			leavecalc.FormatDays(st.LeaveUsedMin), leavecalc.FormatDays(st.LeaveUsedMin))
	}
	start := fmt.Sprintf("%d-01-01", year)
	end := fmt.Sprintf("%d-12-31", year)
	openReq := fmt.Sprintf("OPEN-USED:%s:%d", userID, year)

	// 1) 사용을 줄이는 경우: 수정·초기 입력 선사용(오래된 순)부터, 남는 분은 OPEN-USED 소비를 되돌린다.
	if cut := st.UsedMin - usedMin; cut > 0 {
		left, err := s.reduceEditableAdvances(tx, userID, end, cut)
		if err != nil {
			return res, err
		}
		if left > 0 {
			if err := s.restoreOpenUsed(tx, userID, openReq, end, left); err != nil {
				return res, err
			}
		}
	}
	// 2) 부여 변경. 줄여서 대상 부여의 소비가 부여를 넘으면 OPEN-USED 소비분을 되돌려 놓고(아래 4에서 선사용으로 다시 기록),
	//    승인 휴가 소비는 건드리지 않는다.
	if dg := grantMin - st.GrantMin; dg != 0 {
		var targetMin int
		if err := tx.QueryRow(`SELECT minutes FROM leave_grants WHERE grant_id=?`, targetID).Scan(&targetMin); err != nil {
			return res, err
		}
		nm := targetMin + dg
		if nm < 0 {
			return res, fmt.Errorf("부여 일수를 이만큼 줄일 수 없습니다(다른 부여분이 있어 대상 부여가 음수가 됩니다)")
		}
		if dg < 0 {
			if err := s.freeTargetGrant(tx, userID, targetID, openReq, nm); err != nil {
				return res, err
			}
		}
		if _, err := tx.Exec(`UPDATE leave_grants SET minutes=? WHERE grant_id=?`, nm, targetID); err != nil {
			return res, err
		}
	}
	// 3) 부여가 늘었으면 오래된 선사용부터 자동 정산
	if _, err := s.SettleAdvances(tx, userID, start); err != nil {
		return res, err
	}
	// 4) 사용을 늘려야 하는 분(현재 사용 < 목표): 남은 부여만큼 소비, 나머지는 선사용
	cur, _, err := s.correctionState(tx, userID, year)
	if err != nil {
		return res, err
	}
	if add := usedMin - cur.UsedMin; add > 0 {
		avail, err := s.validRemaining(tx, userID, start)
		if err != nil {
			return res, err
		}
		take := add
		if take > avail {
			take = avail
		}
		if take > 0 {
			if err := s.ConsumeApproved(tx, userID, openReq, start, take); err != nil {
				return res, fmt.Errorf("사용 일수를 반영하지 못했습니다. 잠시 후 다시 시도하세요")
			}
		}
		if add > take {
			note := "부여·사용 일수 수정: " + reason
			if err := s.recordAdvanceNoSettle(tx, userID, "correction", note, add-take, actorID); err != nil {
				return res, err
			}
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
	after, _, err := s.correctionState(tx, userID, year)
	if err != nil {
		return res, err
	}
	id := "LX-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := tx.Exec(`INSERT INTO leave_corrections(corr_id, user_id, org_id, year, before_grant_min, after_grant_min,
		before_used_min, after_used_min, reason, created_by, advance_after_min) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		id, userID, orgID, year, st.GrantMin, grantMin, st.UsedMin, usedMin, reason, actorID, after.AdvanceMin); err != nil {
		return res, err
	}
	bal, err := s.BalanceOn(tx, userID, s.asOf())
	if err != nil {
		return res, fmt.Errorf("수정 후 잔여를 계산하지 못했습니다")
	}
	res.RemainAfter = bal.RemainMinutes // 화면 잔여(예정 미차감)
	res.ScheduledAfter = bal.ReservedMinutes // 95-281: 예약(결재 중 + 승인 후 미도래)
	res.AdvanceAfter = after.AdvanceMin
	if err := tx.Commit(); err != nil {
		return res, err
	}
	res.Changed = true
	return res, nil
}

// validRemaining 지금 쓸 수 있는 부여 잔량(결재 중 예약·미정산 선사용 반영 전).
func (s *Service) validRemaining(q execer, userID, asOf string) (int, error) {
	grants, _, err := s.loadGrants(q, userID)
	if err != nil {
		return 0, err
	}
	cons, err := s.loadCons(q, userID)
	if err != nil {
		return 0, err
	}
	return leavecalc.ValidRemainingMinutes(grants, cons, asOf)
}

// recordAdvanceNoSettle 선사용을 기록한다. 이 시점에는 소비할 잔량이 없으므로 정산은 건너뛴다.
func (s *Service) recordAdvanceNoSettle(q execer, userID, source, note string, minutes int, by string) error {
	if minutes <= 0 {
		return nil
	}
	id := "AV-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err := q.Exec(`INSERT INTO leave_advances(advance_id, user_id, minutes, source, note, created_by) VALUES (?,?,?,?,?,?)`,
		id, userID, minutes, source, strings.TrimSpace(note), by)
	return err
}

// reduceEditableAdvances 수정·초기 입력으로 생긴 선사용을 오래된 순으로 cut 만큼 줄이고, 못 줄인 나머지를 돌려준다.
// 미정산 분을 먼저 줄이고, 그래도 남으면 정산에 쓴 부여분을 되돌려(음수 소비) 정산을 취소한다.
func (s *Service) reduceEditableAdvances(q execer, userID, end string, cut int) (int, error) {
	rows, err := q.Query(`SELECT advance_id, minutes, settled_minutes FROM leave_advances
		WHERE user_id=? AND status='open' AND source IN `+editableAdvanceSources+` ORDER BY created_at, rowid`, userID)
	if err != nil {
		return cut, err
	}
	type adv struct {
		id             string
		minutes, setld int
	}
	var list []adv
	for rows.Next() {
		var a adv
		if err := rows.Scan(&a.id, &a.minutes, &a.setld); err != nil {
			rows.Close()
			return cut, err
		}
		list = append(list, a)
	}
	rows.Close()
	for _, a := range list {
		if cut == 0 {
			break
		}
		// 미정산 분
		un := a.minutes - a.setld
		take := un
		if take > cut {
			take = cut
		}
		newMin, newSet := a.minutes-take, a.setld
		cut -= take
		// 정산분 되돌림
		if cut > 0 && newSet > 0 {
			back := newSet
			if back > cut {
				back = cut
			}
			if err := s.unsettle(q, userID, a.id, end, back); err != nil {
				return cut, err
			}
			newMin -= back
			newSet -= back
			cut -= back
		}
		if newMin <= 0 {
			if _, err := q.Exec(`UPDATE leave_advances SET status='cancelled', settled_minutes=0 WHERE advance_id=?`, a.id); err != nil {
				return cut, err
			}
			continue
		}
		if _, err := q.Exec(`UPDATE leave_advances SET minutes=?, settled_minutes=? WHERE advance_id=?`, newMin, newSet, a.id); err != nil {
			return cut, err
		}
	}
	return cut, nil
}

// unsettle 선사용 정산에 쓴 부여분을 minutes 만큼 돌려놓는다(음수 advance 소비).
func (s *Service) unsettle(q execer, userID, advID, end string, minutes int) error {
	rows, err := q.Query(`SELECT c.grant_id, COALESCE(SUM(c.minutes),0) FROM leave_consumptions c
		WHERE c.leave_req_id=? AND c.kind=? GROUP BY c.grant_id HAVING SUM(c.minutes)>0`, advMarker(advID), leavecalc.KindAdvance)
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
			VALUES (?,?,?,?,?,?)`, cid, userID, r.gid, advMarker(advID), -take, leavecalc.KindAdvance); err != nil {
			return err
		}
		left -= take
	}
	if left > 0 {
		return fmt.Errorf("선사용 정산을 되돌리지 못했습니다")
	}
	return nil
}

// freeTargetGrant 부여를 newMin 으로 줄이기 전에, 대상 부여의 소비가 newMin 을 넘는 만큼 OPEN-USED 소비를 되돌려 놓는다.
// 승인 휴가 등 다른 소비로 newMin 을 못 맞추면 최소 부여 일수를 알려 주고 거부한다.
func (s *Service) freeTargetGrant(q execer, userID, targetID, openReq string, newMin int) error {
	var consumed, openOnTarget int
	_ = q.QueryRow(`SELECT COALESCE(SUM(minutes),0) FROM leave_consumptions WHERE grant_id=? AND kind IN (?,?,?)`,
		targetID, leavecalc.KindUse, leavecalc.KindRestore, leavecalc.KindAdvance).Scan(&consumed)
	if consumed <= newMin {
		return nil
	}
	_ = q.QueryRow(`SELECT COALESCE(SUM(minutes),0) FROM leave_consumptions WHERE grant_id=? AND leave_req_id=? AND kind IN (?,?)`,
		targetID, openReq, leavecalc.KindUse, leavecalc.KindRestore).Scan(&openOnTarget)
	over := consumed - newMin
	if over > openOnTarget {
		return fmt.Errorf("승인된 휴가가 이미 쓴 분보다 부여 일수를 작게 수정할 수 없습니다(이 부여는 최소 %s)", leavecalc.FormatDays(consumed-openOnTarget))
	}
	cid := "LC-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err := q.Exec(`INSERT INTO leave_consumptions(cons_id, user_id, grant_id, leave_req_id, minutes, kind)
		VALUES (?,?,?,?,?,?)`, cid, userID, targetID, openReq, -over, leavecalc.KindRestore)
	return err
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
	AdvanceLabel               string // 「선사용 N일 포함」(없으면 빈 값)
	Reason, By, At             string
}

// Corrections 직원의 수정 이력(최신순). userID 가 비면 빈 결과.
func (s *Service) Corrections(userID string) ([]CorrectionRow, error) {
	rows, err := s.DB.Query(`SELECT c.corr_id, c.user_id, COALESCE(u.full_name,''), c.year, c.before_grant_min, c.after_grant_min,
		c.before_used_min, c.after_used_min, COALESCE(c.advance_after_min,0), c.reason, COALESCE(NULLIF(a.full_name,''),c.created_by), c.created_at
		FROM leave_corrections c LEFT JOIN users u ON u.user_id=c.user_id LEFT JOIN users a ON a.user_id=c.created_by
		WHERE c.user_id=? ORDER BY c.created_at DESC, c.rowid DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CorrectionRow
	for rows.Next() {
		var r CorrectionRow
		var y, gb, ga, ub, ua, adv int
		if err := rows.Scan(&r.CorrID, &r.UserID, &r.Name, &y, &gb, &ga, &ub, &ua, &adv, &r.Reason, &r.By, &r.At); err != nil {
			return nil, err
		}
		r.Year = fmt.Sprint(y)
		r.GrantBefore, r.GrantAfter = leavecalc.FormatDays(gb), leavecalc.FormatDays(ga)
		r.UsedBefore, r.UsedAfter = leavecalc.FormatDays(ub), leavecalc.FormatDays(ua)
		if adv > 0 {
			r.AdvanceLabel = "선사용 " + leavecalc.FormatDays(adv) + " 포함"
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
