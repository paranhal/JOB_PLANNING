package leaveledger

import (
	"strings"
	"time"

	"customer-support/internal/service/leavecalc"
)

// ScheduledSplit 95-281: 결재 완료(승인)됐지만 휴가 일자가 아직 오지 않은 연차 분.
//
//	Direct   문서(leave_request_days)의 일자 > 오늘 인 분의 합. 소비 행과 무관하게 문서에서 직접 센다 = 「예약(승인 후 미도래)」.
//	InLedger Direct 중 이미 원장 소비(use/restore 순합)에 들어 있는 몫. 사용 일수·수정 하한에서 빼야 하는 분.
//
// 오늘과 지난 일자는 사용이다. 연차를 차감하는 구분의 승인 문서만 보고, 취소 대기·취소·반려·철회는 제외한다.
// 일자 행이 없는 문서는 start~end 달력일 비율과 work_minutes 로 대체 계산한다.
type ScheduledSplit struct {
	Direct   int
	InLedger int
	// Advance 예정 중 선사용(마이너스)으로 이미 잔여에 반영된 몫. 사용 가능에서 예약을 뺄 때 두 번 빼지 않도록 되돌린다.
	Advance int
}

// ScheduledMinutes 예약 중 승인 후 미도래 분(Direct).
func (s *Service) ScheduledMinutes(q execer, userID, today string) (int, error) {
	sp, err := s.ScheduledSplitOf(q, userID, today, "")
	return sp.Direct, err
}

// ScheduledSplitOf exceptReq 문서는 뺀다(승인 직후·소비 전 잔여를 구할 때).
func (s *Service) ScheduledSplitOf(q execer, userID, today, exceptReq string) (ScheduledSplit, error) {
	var out ScheduledSplit
	if q == nil {
		q = s.DB
	}
	yearEnd := ""
	if len(today) >= 4 {
		yearEnd = today[:4] + "-12-31"
	}
	rows, err := q.Query(`SELECT r.leave_req_id, r.type_key, r.start_date, r.end_date, COALESCE(r.work_minutes,0), COALESCE(r.advance_minutes,0),
			COALESCE((SELECT SUM(minutes) FROM leave_request_days d WHERE d.leave_req_id=r.leave_req_id),0),
			(SELECT COUNT(*) FROM leave_request_days d WHERE d.leave_req_id=r.leave_req_id),
			COALESCE((SELECT SUM(minutes) FROM leave_request_days d WHERE d.leave_req_id=r.leave_req_id AND d.leave_date>? AND d.leave_date<=?),0),
			COALESCE((SELECT SUM(CASE c.kind WHEN ? THEN c.minutes WHEN ? THEN c.minutes ELSE 0 END) FROM leave_consumptions c WHERE c.leave_req_id=r.leave_req_id),0)
		FROM leave_requests r
		WHERE r.user_id=? AND r.status='approved' AND COALESCE(r.cancel_request_id,'')='' AND r.leave_req_id<>?
		  AND r.end_date>?`, today, yearEnd, leavecalc.KindUse, leavecalc.KindRestore, userID, exceptReq, today)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, typ, start, end string
		var work, adv, dsum, dn, fut, net int
		if err := rows.Scan(&id, &typ, &start, &end, &work, &adv, &dsum, &dn, &fut, &net); err != nil {
			return out, err
		}
		if !leavecalc.DeductsBalance(typ) {
			continue
		}
		tot := dsum
		if dn == 0 { // 일자 행이 없으면 start~end 와 work_minutes 로 대체한다.
			tot = work
			fut = fallbackFuture(start, end, today, yearEnd, work)
		}
		if fut <= 0 || tot <= 0 {
			continue
		}
		if fut > tot {
			fut = tot
		}
		out.Direct += fut
		if adv > 0 {
			part := adv * fut / tot
			if fut >= tot || part > adv {
				part = adv
			}
			out.Advance += part
		}
		if net > 0 {
			part := net * fut / tot
			if fut >= tot || part > net {
				part = net
			}
			out.InLedger += part
		}
	}
	return out, rows.Err()
}

// fallbackFuture 일자 행이 없는 문서: work_minutes 를 start~end 달력일에 고르게 나눠 오늘 이후(해당 연도 안) 몫을 구한다.
func fallbackFuture(start, end, today, yearEnd string, work int) int {
	a, e1 := time.Parse("2006-01-02", strings.TrimSpace(start))
	b, e2 := time.Parse("2006-01-02", strings.TrimSpace(end))
	t, e3 := time.Parse("2006-01-02", strings.TrimSpace(today))
	if e1 != nil || e2 != nil || e3 != nil || b.Before(a) || work <= 0 {
		return 0
	}
	total := int(b.Sub(a).Hours()/24) + 1
	if ye, err := time.Parse("2006-01-02", yearEnd); err == nil && b.After(ye) {
		b = ye
	}
	first := a
	if !first.After(t) {
		first = t.AddDate(0, 0, 1)
	}
	if first.After(b) {
		return 0
	}
	days := int(b.Sub(first).Hours()/24) + 1
	return work * days / total
}
