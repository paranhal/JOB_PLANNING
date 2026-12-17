package leaveledger

import (
	"fmt"
	"strings"
	"time"

	"customer-support/internal/service/leavecalc"
)

type Snapshot struct {
	Registered     bool
	Measurable     bool
	RemainLabel    string
	RemainNegative bool // 95-277
	// 95-280: 화면 잔여(RemainLabel)는 예정을 차감하지 않은 값, AvailableLabel 은 신청에 쓸 수 있는 값(예정·결재 중 제외).
	ScheduledMin   int
	ScheduledLabel string
	AvailableLabel string
	RemainText     string // 화면 잔여(95-281부터 예정은 예약 칸으로 옮겨 잔여 칸에는 붙이지 않는다)
	// 95-281: 예약 = 결재 중 + 승인 후 미도래. 잔여는 예약을 차감하지 않고, 사용 가능 = 잔여 − 예약.
	ReservedMin    int
	ReservedLabel  string
	ReservedTitle  string // 툴팁 「결재 중 N일 · 승인 후 미도래 N일」
	AdvanceLabel   string // 95-277 미정산 선사용
	GrantedLabel   string
	UsedLabel      string
	PendingLabel   string
	ExpireOn       string
	Balance        leavecalc.Balance
}

func UnregisteredRemain() string { return "— (기초 잔액 등록 필요)" }

// 95-230: 연차 계산·목록 대상이 아닌 역할 계정. 조직관리자·비전관리자는 실제 개인이 아니고 C-Level 은 목록에 둘 필요가 없다.
// 팀 휴가·휴가 관리·미등록 명단·기초 잔액·결근 목록이 모두 이 한 곳의 판정을 쓴다.
const leaveSubjectSQL = `COALESCE(u.role,'') NOT IN ('org_admin','vision_admin','c_level')`

// IsLeaveSubject 연차 대상 여부(역할 계정·C-Level 은 아니다).
func IsLeaveSubject(role string) bool {
	switch strings.TrimSpace(role) {
	case "org_admin", "vision_admin", "c_level":
		return false
	}
	return true
}

func (s *Service) Snapshot(userID, asOf string) (Snapshot, error) {
	if asOf == "" {
		asOf = s.asOf()
	}
	out := Snapshot{ExpireOn: fiscalExpire(asOf)}
	ok, err := s.IsRegistered(s.DB, userID)
	if err != nil {
		return out, err
	}
	out.Registered = ok
	if !ok {
		// 95-230: 기초 잔액이 없어도 결재 완료 휴가(사용)·결재 중 휴가(예약)는 일수로 보인다. 발생·잔여만 「—」. 원장은 바꾸지 않는다.
		used, pending, e := s.leaveMinutesThisYear(userID, asOf)
		if e != nil {
			return out, e
		}
		if sp, e := s.ScheduledSplitOf(s.DB, userID, s.asOf(), ""); e == nil && sp.Direct > 0 {
			if sp.Direct > used {
				sp.Direct = used
			}
			used -= sp.Direct
			out.ScheduledMin = sp.Direct
			out.ScheduledLabel = leavecalc.FormatDays(sp.Direct)
		}
		out.ReservedMin = pending + out.ScheduledMin
		out.ReservedLabel = leavecalc.FormatDays(out.ReservedMin)
		out.ReservedTitle = reservedTitle(pending, out.ScheduledMin)
		out.RemainLabel = UnregisteredRemain()
		out.RemainText = out.RemainLabel
		out.GrantedLabel = "—"
		out.UsedLabel, out.PendingLabel = leavecalc.FormatDays(used), leavecalc.FormatDays(pending)
		return out, nil
	}
	bal, err := s.Balance(userID, asOf)
	if err != nil {
		return out, err
	}
	out.Balance = bal
	out.Measurable = bal.Measurable
	if !bal.Measurable {
		out.RemainLabel = UnregisteredRemain()
		out.RemainText = out.RemainLabel
		out.GrantedLabel, out.UsedLabel, out.PendingLabel = "—", "—", "—"
		return out, nil
	}
	out.GrantedLabel = leavecalc.FormatDays(bal.GrantedMinutes)
	out.UsedLabel = leavecalc.FormatDays(bal.UsedMinutes)
	out.PendingLabel = leavecalc.FormatDays(bal.PendingMinutes)
	out.RemainLabel = leavecalc.FormatDays(bal.RemainMinutes)
	out.RemainNegative = bal.RemainMinutes < 0 // 95-277: 붉은색 「-N일」
	out.RemainText = out.RemainLabel
	out.AvailableLabel = leavecalc.FormatDays(bal.AvailableMinutes)
	out.ScheduledMin = bal.ScheduledMinutes
	out.ScheduledLabel = leavecalc.FormatDays(bal.ScheduledMinutes)
	out.ReservedMin = bal.ReservedMinutes
	out.ReservedLabel = leavecalc.FormatDays(bal.ReservedMinutes)
	out.ReservedTitle = reservedTitle(bal.PendingMinutes, bal.ScheduledMinutes)
	out.AdvanceLabel = leavecalc.FormatDays(bal.AdvanceMinutes)
	return out, nil
}

// leaveMinutesThisYear 올해(asOf 의 연도) 연차를 차감하는 구분의 승인 분(사용)·결재 중 분(예약). 반려·철회·취소 문서는 합산하지 않는다.
// 미등록자는 문서의 deduct_minutes 가 0 이라 환산 분(work_minutes)을 쓴다.
func (s *Service) leaveMinutesThisYear(userID, asOf string) (used, pending int, err error) {
	year := asOf
	if len(year) >= 4 {
		year = year[:4]
	} else {
		year = s.asOf()[:4]
	}
	rows, err := s.DB.Query(`SELECT type_key, status, COALESCE(work_minutes,0) FROM leave_requests
		WHERE user_id=? AND substr(start_date,1,4)=? AND status IN ('pending','approved')`, userID, year)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, st string
		var m int
		if err := rows.Scan(&key, &st, &m); err != nil {
			return 0, 0, err
		}
		if !leavecalc.DeductsBalance(key) {
			continue
		}
		if st == "approved" {
			used += m
		} else {
			pending += m
		}
	}
	return used, pending, rows.Err()
}

// reservedTitle 예약 칸 툴팁. 결재 중과 승인 후 미도래를 나눠 보인다.
func reservedTitle(pending, scheduled int) string {
	return "결재 중 " + leavecalc.FormatDays(pending) + " · 승인 후 미도래 " + leavecalc.FormatDays(scheduled)
}

func fiscalExpire(asOf string) string {
	asOf = strings.TrimSpace(asOf)
	if len(asOf) >= 4 {
		return asOf[:4] + "-12-31"
	}
	return fmt.Sprintf("%d-12-31", time.Now().Year())
}

type YearItem struct {
	LeaveReqID string
	DocNo      string
	TypeKey    string
	TypeLabel  string
	StartDate  string
	EndDate    string
	Status     string
	LeaveLabel string
	AbsLabel   string
	Military   bool
}

func (s *Service) YearUsage(userID, year string) ([]YearItem, []YearItem, error) {
	if len(year) < 4 {
		year = s.asOf()[:4]
	}
	year = year[:4]
	rows, err := s.DB.Query(`SELECT leave_req_id, doc_no, type_key, start_date, end_date, status,
		COALESCE(deduct_minutes,0), COALESCE(absence_minutes,0)
		FROM leave_requests
		WHERE user_id=? AND substr(start_date,1,4)=? AND status IN ('pending','approved','cancelled')
		ORDER BY start_date, created_at`, userID, year)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var used, military []YearItem
	for rows.Next() {
		var it YearItem
		var deduct, abs int
		if err := rows.Scan(&it.LeaveReqID, &it.DocNo, &it.TypeKey, &it.StartDate, &it.EndDate, &it.Status, &deduct, &abs); err != nil {
			return nil, nil, err
		}
		td, _ := leavecalc.TypeByKey(it.TypeKey)
		it.TypeLabel = td.Label
		if it.TypeLabel == "" {
			it.TypeLabel = it.TypeKey
		}
		it.LeaveLabel = leavecalc.FormatDays(deduct)
		it.AbsLabel = leavecalc.FormatDays(abs)
		it.Military = it.TypeKey == leavecalc.TypeMilitaryTraining
		if it.Military {
			military = append(military, it)
			continue
		}
		used = append(used, it)
	}
	return used, military, rows.Err()
}

type MemberRow struct {
	UserID, Name, OrgID, OrgName, HireDate string
	AutoEnabled                            bool
	Snapshot                               Snapshot
	// Schedule 95-230: 올해 승인된 휴가 일정 요약(예: 11/13 연차 · 11/30 반차). 연차 등록과 무관하게 채운다.
	Schedule string
}

func (s *Service) OrgMemberRows(orgID, asOf string) ([]MemberRow, error) {
	if asOf == "" {
		asOf = s.asOf()
	}
	q := `SELECT u.user_id, COALESCE(NULLIF(TRIM(u.full_name),''), u.username, ''), COALESCE(u.org_id,''),
		COALESCE(o.org_name,''), COALESCE(p.hire_date,''), COALESCE(p.leave_auto_enabled,0)
		FROM users u
		LEFT JOIN employee_profiles p ON p.user_id=u.user_id
		LEFT JOIN orgs o ON o.org_id=u.org_id
		WHERE COALESCE(u.is_active,1)=1 AND u.deleted_at IS NULL AND ` + leaveSubjectSQL
	args := []any{}
	if strings.TrimSpace(orgID) != "" {
		q += ` AND u.org_id=?`
		args = append(args, orgID)
	}
	q += ` ORDER BY o.org_name, u.full_name`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sched, err := s.approvedSchedules(orgID, asOf)
	if err != nil {
		return nil, err
	}
	var out []MemberRow
	for rows.Next() {
		var r MemberRow
		var auto int
		if err := rows.Scan(&r.UserID, &r.Name, &r.OrgID, &r.OrgName, &r.HireDate, &auto); err != nil {
			return nil, err
		}
		r.AutoEnabled = auto == 1
		sn, err := s.Snapshot(r.UserID, asOf)
		if err != nil {
			return nil, err
		}
		r.Snapshot = sn
		r.Schedule = sched[r.UserID]
		out = append(out, r)
	}
	return out, rows.Err()
}

// approvedSchedules 95-230: 올해 승인된 휴가를 사용자별 「11/13 연차 · 11/30 반차」 문자열로 만든다. 조직을 지정하면 그 조직 사용자만(조직 격리).
func (s *Service) approvedSchedules(orgID, asOf string) (map[string]string, error) {
	year := s.asOf()[:4]
	if len(asOf) >= 4 {
		year = asOf[:4]
	}
	q := `SELECT l.user_id, l.type_key, l.start_date, COALESCE(l.end_date,'')
		FROM leave_requests l JOIN users u ON u.user_id=l.user_id
		WHERE l.status='approved' AND substr(l.start_date,1,4)=?`
	args := []any{year}
	if strings.TrimSpace(orgID) != "" {
		q += ` AND u.org_id=?`
		args = append(args, orgID)
	}
	q += ` ORDER BY l.start_date, l.created_at`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	parts := map[string][]string{}
	for rows.Next() {
		var uid, key, start, end string
		if err := rows.Scan(&uid, &key, &start, &end); err != nil {
			return nil, err
		}
		label := key
		if td, ok := leavecalc.TypeByKey(key); ok && td.Label != "" {
			label = td.Label
		}
		d := scheduleDay(start)
		if end != "" && end != start {
			d += "~" + scheduleDay(end)
		}
		parts[uid] = append(parts[uid], d+" "+label)
	}
	out := map[string]string{}
	for uid, p := range parts {
		out[uid] = strings.Join(p, " · ")
	}
	return out, rows.Err()
}

func scheduleDay(d string) string {
	d = strings.TrimSpace(d)
	if len(d) >= 10 {
		return strings.TrimLeft(d[5:7], "0") + "/" + strings.TrimLeft(d[8:10], "0")
	}
	return d
}

type GapRow struct {
	UserID, Name, OrgID, OrgName, HireDate, Reason string
}

func (s *Service) GapRows(orgID string) ([]GapRow, []GapRow, error) {
	rows, err := s.OrgMemberRows(orgID, s.asOf())
	if err != nil {
		return nil, nil, err
	}
	var unreg, nohire []GapRow
	for _, r := range rows {
		if !r.Snapshot.Registered {
			unreg = append(unreg, GapRow{r.UserID, r.Name, r.OrgID, r.OrgName, r.HireDate, "연차 미등록"})
		}
		if strings.TrimSpace(r.HireDate) == "" {
			nohire = append(nohire, GapRow{r.UserID, r.Name, r.OrgID, r.OrgName, r.HireDate, "입사일 없음"})
		}
	}
	return unreg, nohire, nil
}

type AbsenceRow struct {
	AbsenceID, UserID, Name, OrgID, LeaveReqID, Kind, Note, CreatedAt string
	Minutes                                                           int
	DaysLabel                                                         string
}

func (s *Service) AbsenceRows(orgID, month string) ([]AbsenceRow, error) {
	if len(month) >= 7 {
		month = month[:7]
	}
	q := `SELECT a.absence_id, a.user_id, COALESCE(NULLIF(TRIM(u.full_name),''), u.username, ''), COALESCE(u.org_id,''),
		COALESCE(a.leave_req_id,''), a.minutes, a.kind, COALESCE(a.note,''), IFNULL(a.created_at,'')
		FROM leave_absence_records a
		JOIN users u ON u.user_id=a.user_id
		WHERE ` + leaveSubjectSQL
	args := []any{}
	if strings.TrimSpace(orgID) != "" {
		q += ` AND u.org_id=?`
		args = append(args, orgID)
	}
	if month != "" {
		q += ` AND substr(datetime(IFNULL(a.created_at,''),'+9 hours'),1,7)=?`
		args = append(args, month)
	}
	q += ` ORDER BY a.created_at DESC`
	rs, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []AbsenceRow
	for rs.Next() {
		var r AbsenceRow
		if err := rs.Scan(&r.AbsenceID, &r.UserID, &r.Name, &r.OrgID, &r.LeaveReqID, &r.Minutes, &r.Kind, &r.Note, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.DaysLabel = leavecalc.FormatDays(r.Minutes)
		out = append(out, r)
	}
	return out, rs.Err()
}

type HistoryRow struct {
	Kind, Key, Days, On, Note, Source string
}

func (s *Service) History(userID string) ([]HistoryRow, error) {
	rows, err := s.DB.Query(`SELECT grant_key, minutes, granted_on, expires_on, source, COALESCE(note,'')
		FROM leave_grants WHERE user_id=? ORDER BY granted_on, created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoryRow
	for rows.Next() {
		var key, granted, expires, source, note string
		var min int
		if err := rows.Scan(&key, &min, &granted, &expires, &source, &note); err != nil {
			return nil, err
		}
		out = append(out, HistoryRow{
			Kind: "부여", Key: key, Days: leavecalc.FormatDays(min),
			On: granted, Note: strings.TrimSpace(note + " " + expires), Source: source,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	cons, err := s.loadCons(s.DB, userID)
	if err != nil {
		return nil, err
	}
	for _, c := range cons {
		out = append(out, HistoryRow{
			Kind: c.Kind, Key: c.GrantKey, Days: leavecalc.FormatDays(c.Minutes), Source: "consumption",
		})
	}
	return out, nil
}

type SettleRow struct {
	UserID, Name, HireDate string
	FiscalRemain           string
	HireRemain             string
}

func (s *Service) SettlementRows(orgID, asOf string) ([]SettleRow, error) {
	members, err := s.OrgMemberRows(orgID, asOf)
	if err != nil {
		return nil, err
	}
	pol := s.policyFor(s.DB, orgID)
	var out []SettleRow
	for _, m := range members {
		r := SettleRow{UserID: m.UserID, Name: m.Name, HireDate: m.HireDate, FiscalRemain: m.Snapshot.RemainLabel, HireRemain: "—"}
		if strings.TrimSpace(m.HireDate) != "" {
			bal, err := leavecalc.Evaluate(m.HireDate, asOf, pol, nil, 0)
			if err == nil && bal.Measurable {
				r.HireRemain = leavecalc.FormatDays(bal.AvailableMinutes)
			}
		}
		out = append(out, r)
	}
	return out, nil
}
