package leaveledger

import (
	"fmt"
	"strings"

	"github.com/google/uuid"

	"customer-support/internal/service/leavecalc"
)

// 95-277: 연차 마이너스(선사용).
// 잔여 = 기존 Available − 미정산 선사용(음수 허용). 새 부여가 생기면 오래된 선사용부터 같은 트랜잭션에서 정산한다.
// 정산은 leave_consumptions 에 kind=advance 로 부여분을 소비하고, 선사용 행의 settled_minutes 를 올린다.
// kind=advance 는 「사용」에 합산하지 않으므로 잔여를 두 번 줄이지 않는다.

func advMarker(advanceID string) string { return "ADV:" + advanceID }

// AdvanceOutstanding 미정산 선사용 합(분).
func (s *Service) AdvanceOutstanding(q execer, userID string) (int, error) {
	if q == nil {
		q = s.DB
	}
	var n int
	err := q.QueryRow(`SELECT COALESCE(SUM(minutes-settled_minutes),0) FROM leave_advances WHERE user_id=? AND status='open'`, userID).Scan(&n)
	return n, err
}

// RecordAdvance 선사용 한 줄을 기록하고, 이미 정산 가능한 부여분이 있으면 곧바로 정산한다.
func (s *Service) RecordAdvance(q execer, userID, leaveReqID, source, note string, minutes int, by string) error {
	if minutes <= 0 {
		return nil
	}
	if q == nil {
		q = s.DB
	}
	id := "AV-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := q.Exec(`INSERT INTO leave_advances(advance_id, user_id, leave_req_id, minutes, source, note, created_by)
		VALUES (?,?,?,?,?,?,?)`, id, userID, nullIfEmpty(leaveReqID), minutes, source, strings.TrimSpace(note), by); err != nil {
		return err
	}
	_, err := s.SettleAdvances(q, userID, "")
	return err
}

func nullIfEmpty(v string) any {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return v
}

// SettleAdvances 새 부여분으로 미정산 선사용을 오래된 순서대로 정산한다. 정산한 분(분)을 돌려준다.
func (s *Service) SettleAdvances(q execer, userID, asOf string) (int, error) {
	if q == nil {
		q = s.DB
	}
	if asOf == "" {
		asOf = s.asOf()
	}
	rows, err := q.Query(`SELECT advance_id, minutes-settled_minutes FROM leave_advances
		WHERE user_id=? AND status='open' AND minutes>settled_minutes ORDER BY created_at, rowid`, userID)
	if err != nil {
		return 0, err
	}
	type adv struct {
		id   string
		left int
	}
	var list []adv
	for rows.Next() {
		var a adv
		if err := rows.Scan(&a.id, &a.left); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, a)
	}
	rows.Close()
	if len(list) == 0 {
		return 0, nil
	}
	grants, ids, err := s.loadGrants(q, userID)
	if err != nil {
		return 0, err
	}
	cons, err := s.loadCons(q, userID)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, a := range list {
		used, left, err := leavecalc.ConsumeFIFOPartial(grants, cons, a.left, asOf)
		if err != nil {
			return total, err
		}
		take := a.left - left
		if take <= 0 {
			break // 더 정산할 부여분이 없다
		}
		for _, u := range used {
			gid := ids[u.GrantKey]
			if gid == "" {
				return total, fmt.Errorf("부여분이 없다: %s", u.GrantKey)
			}
			cid := "LC-" + strings.ReplaceAll(uuid.NewString(), "-", "")
			if _, err := q.Exec(`INSERT INTO leave_consumptions(cons_id, user_id, grant_id, leave_req_id, minutes, kind)
				VALUES (?,?,?,?,?,?)`, cid, userID, gid, advMarker(a.id), u.Minutes, leavecalc.KindAdvance); err != nil {
				return total, err
			}
			cons = append(cons, leavecalc.Consumption{GrantKey: u.GrantKey, Minutes: u.Minutes, Kind: leavecalc.KindAdvance})
		}
		if _, err := q.Exec(`UPDATE leave_advances SET settled_minutes=settled_minutes+? WHERE advance_id=?`, take, a.id); err != nil {
			return total, err
		}
		total += take
	}
	return total, nil
}

// cancelAdvancesFor 취소·회수 시 이 문서의 선사용을 되돌린다. 정산에 쓴 부여분은 음수 advance 줄로 돌려주고(만료분 제외) 행은 cancelled.
func (s *Service) cancelAdvancesFor(q execer, userID, leaveReqID string) error {
	rows, err := q.Query(`SELECT advance_id FROM leave_advances WHERE leave_req_id=? AND status='open'`, leaveReqID)
	if err != nil {
		return err
	}
	var idsOpen []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		idsOpen = append(idsOpen, id)
	}
	rows.Close()
	today := s.asOf()
	for _, id := range idsOpen {
		r2, err := q.Query(`SELECT c.grant_id, g.expires_on, COALESCE(SUM(c.minutes),0) FROM leave_consumptions c
			JOIN leave_grants g ON g.grant_id=c.grant_id WHERE c.leave_req_id=? AND c.kind=? GROUP BY c.grant_id, g.expires_on`,
			advMarker(id), leavecalc.KindAdvance)
		if err != nil {
			return err
		}
		type back struct {
			gid, exp string
			min      int
		}
		var backs []back
		for r2.Next() {
			var b back
			if err := r2.Scan(&b.gid, &b.exp, &b.min); err != nil {
				r2.Close()
				return err
			}
			backs = append(backs, b)
		}
		r2.Close()
		for _, b := range backs {
			if b.min <= 0 || (b.exp != "" && b.exp < today) {
				continue
			}
			cid := "LC-" + strings.ReplaceAll(uuid.NewString(), "-", "")
			if _, err := q.Exec(`INSERT INTO leave_consumptions(cons_id, user_id, grant_id, leave_req_id, minutes, kind)
				VALUES (?,?,?,?,?,?)`, cid, userID, b.gid, advMarker(id), -b.min, leavecalc.KindAdvance); err != nil {
				return err
			}
		}
		if _, err := q.Exec(`UPDATE leave_advances SET status='cancelled' WHERE advance_id=?`, id); err != nil {
			return err
		}
	}
	return nil
}

// AdvanceOfRequest 문서에 묶인 선사용 분(취소된 행 제외)과 그중 정산된 분.
func (s *Service) AdvanceOfRequest(leaveReqID string) (minutes, settled int) {
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(minutes),0), COALESCE(SUM(settled_minutes),0) FROM leave_advances
		WHERE leave_req_id=? AND status='open'`, leaveReqID).Scan(&minutes, &settled)
	return
}
