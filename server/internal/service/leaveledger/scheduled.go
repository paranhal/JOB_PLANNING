package leaveledger

import "customer-support/internal/service/leavecalc"

// ScheduledMinutes 95-280: 승인(결재 완료)됐지만 휴가 일자가 아직 오지 않은 연차 분.
// 승인 휴가의 소비(leave_consumptions)를 leave_request_days 의 일자·분 비율로 나눠, 일자 > today 인 몫을 예정으로 본다.
// 오늘(today)과 지난 일자는 사용이다. 원장 행과 승인 시점의 소비는 바꾸지 않고 조회 때만 계산하므로,
// 날짜가 지나면 별도 처리 없이 사용으로 넘어가고 취소·회수(소비 되돌림)는 그대로 동작한다.
func (s *Service) ScheduledMinutes(q execer, userID, today string) (int, error) {
	if q == nil {
		q = s.DB
	}
	rows, err := q.Query(`SELECT net.minutes, d.tot, d.fut FROM (
			SELECT c.leave_req_id AS id, SUM(c.minutes) AS minutes FROM leave_consumptions c
			JOIN leave_requests r ON r.leave_req_id=c.leave_req_id
			WHERE c.user_id=? AND c.kind IN (?,?) AND r.status='approved'
			GROUP BY c.leave_req_id HAVING SUM(c.minutes)>0) net
		JOIN (SELECT leave_req_id, SUM(minutes) AS tot, SUM(CASE WHEN leave_date>? THEN minutes ELSE 0 END) AS fut
			FROM leave_request_days GROUP BY leave_req_id HAVING SUM(CASE WHEN leave_date>? THEN minutes ELSE 0 END)>0) d
		ON d.leave_req_id=net.id`, userID, leavecalc.KindUse, leavecalc.KindRestore, today, today)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	total := 0
	for rows.Next() {
		var net, tot, fut int
		if err := rows.Scan(&net, &tot, &fut); err != nil {
			return 0, err
		}
		if tot <= 0 {
			continue
		}
		part := net * fut / tot
		if fut >= tot || part > net {
			part = net
		}
		total += part
	}
	return total, rows.Err()
}
