package leaveapp

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"customer-support/internal/hwpx"
	"customer-support/internal/model"
	"customer-support/internal/service/approval"
	"customer-support/internal/service/leavecalc"
	"customer-support/internal/service/leaveledger"
)

type Service struct {
	DB     *sql.DB
	Eng    *approval.Engine
	Now    func() time.Time
	Ledger *leaveledger.Service
	// 95-235: 보관한 HWPX 를 두는 폴더(정적 공개되지 않는 곳). 비면 data/leave_docs.
	DocDir string
}

func New(db *sql.DB, eng *approval.Engine) *Service {
	return &Service{DB: db, Eng: eng, Ledger: leaveledger.New(db)}
}

// RoleAccountBlockedMsg 95-230: 역할 계정(조직관리자·비전관리자)이 휴가를 신청할 때의 안내.
const RoleAccountBlockedMsg = "조직관리자 계정은 연차 대상이 아닙니다. 개인 계정으로 신청하세요"

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) ledger() *leaveledger.Service {
	if s.Ledger == nil {
		s.Ledger = leaveledger.New(s.DB)
	}
	if s.Now != nil {
		s.Ledger.Now = s.Now
	}
	return s.Ledger
}

func (s *Service) actor(a approval.Actor) approval.Actor {
	return a
}

func (s *Service) Submit(a approval.Actor, in Input) (string, error) {
	if s == nil || s.DB == nil || s.Eng == nil {
		return "", fmt.Errorf("휴가 서비스가 없다")
	}
	if !a.CanProcess() {
		return "", fmt.Errorf("신청할 수 없다")
	}
	if !leaveledger.IsLeaveSubject(a.Role) { // 95-230
		return "", fmt.Errorf("%s", RoleAccountBlockedMsg)
	}
	in.TypeKey = strings.TrimSpace(in.TypeKey)
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" {
		return "", fmt.Errorf("사유를 입력하세요")
	}
	td, ok := leavecalc.TypeByKey(in.TypeKey)
	if !ok || in.TypeKey == leavecalc.TypeSubstitute {
		return "", fmt.Errorf("구분을 선택하세요")
	}
	_ = td
	in, err := Normalize(in)
	if err != nil {
		return "", err
	}
	head, err := s.Eng.LeaveApprover(a.OrgID)
	if err != nil || head == "" {
		return "", fmt.Errorf("근태허가원을 결재할 조직관리자(조직 아이디+admin)가 없다")
	}
	p, err := s.Eng.GetPolicy(a.OrgID)
	if err != nil {
		return "", err
	}
	if approval.RequireLeaveDeputy(p, head == a.UserID) && strings.TrimSpace(in.ApproverDeputyUserID) == "" {
		return "", fmt.Errorf("대리 결재자를 지정하세요")
	}
	if strings.TrimSpace(in.ApproverDeputyUserID) == a.UserID {
		return "", fmt.Errorf("본인은 대리 결재자가 될 수 없다")
	}
	holidays, err := s.holidayDates()
	if err != nil {
		return "", err
	}
	days, minutes, err := computeDays(in, holidays)
	if err != nil {
		return "", err
	}
	if err := s.assertNoOverlap(a.UserID, days); err != nil {
		return "", err
	}
	prefix := s.docPrefix(a.OrgID)
	day := s.now()
	scope := prefix + ":근태"
	seqDate := day.Format("060102")
	if _, err := s.DB.Exec(`INSERT INTO doc_sequences(scope, seq_date, last_no) VALUES(?,?,1)
		ON CONFLICT(scope, seq_date) DO UPDATE SET last_no=last_no+1`, scope, seqDate); err != nil {
		return "", err
	}
	var seq int
	if err := s.DB.QueryRow(`SELECT last_no FROM doc_sequences WHERE scope=? AND seq_date=?`, scope, seqDate).Scan(&seq); err != nil {
		return "", err
	}
	docNo := leavecalc.FormatDocNo(prefix, day, seq)
	id := "LR-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	phone := strings.TrimSpace(in.Phone)
	if phone == "" {
		phone = s.profilePhone(a.UserID)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE employee_profiles SET phone=COALESCE(phone,'') WHERE user_id=?`, a.UserID); err != nil {
		return "", err
	}
	asOf := in.StartDate
	if asOf == "" {
		asOf = day.Format("2006-01-02")
	}
	mode := strings.TrimSpace(in.ShortageMode)
	if mode == "" && in.AbsenceConsent {
		mode = leavecalc.ShortageAbsence // 기존 동의 체크박스 호환
	}
	if mode != "" && mode != leavecalc.ShortageAdvance && mode != leavecalc.ShortageAbsence {
		return "", fmt.Errorf("부족분 처리 방식이 올바르지 않습니다")
	}
	deduct, absMin, advMin, err := s.ledger().PlanDeduction(tx, a.UserID, in.TypeKey, minutes, asOf, mode)
	if err != nil {
		return "", err
	}
	consent := 0
	if absMin > 0 {
		consent = 1
	}
	shortMode := leavecalc.ShortageAbsence
	if advMin > 0 {
		shortMode = leavecalc.ShortageAdvance
	}
	_, err = tx.Exec(`INSERT INTO leave_requests(
		leave_req_id, org_id, user_id, doc_no, type_key, type_note, period_mode,
		start_date, end_date, start_time, end_time, half_part, work_minutes,
		swap_date, swap_state, reason, destination, contact_phone, deputy_user_id,
		approver_deputy_user_id, status, absence_consent, deduct_minutes, absence_minutes, shortage_mode, advance_minutes)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?, 'draft',?,?,?,?,?)`,
		id, a.OrgID, a.UserID, docNo, in.TypeKey, strings.TrimSpace(in.TypeNote), in.PeriodMode,
		in.StartDate, in.EndDate, nullEmpty(in.StartTime), nullEmpty(in.EndTime), nullEmpty(in.HalfPart), minutes,
		nullEmpty(in.SwapDate), nullEmpty(in.SwapState), in.Reason, strings.TrimSpace(in.Destination), phone,
		nullEmpty(in.DeputyUserID), nullEmpty(in.ApproverDeputyUserID), consent, deduct, absMin, shortMode, advMin)
	if err != nil {
		return "", err
	}
	for _, d := range days {
		min := minutes
		if len(days) > 1 && in.PeriodMode == hwpx.LeavePeriodDays {
			min = minutes / len(days)
		}
		if _, err := tx.Exec(`INSERT INTO leave_request_days(leave_req_id, leave_date, minutes) VALUES (?,?,?)`, id, d, min); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	arID, err := s.Eng.CreateDraft(a.OrgID, approval.DocLeave, id, a.UserID, "근태허가원 "+docNo)
	if err != nil {
		return "", err
	}
	if _, err := s.DB.Exec(`UPDATE leave_requests SET approval_request_id=? WHERE leave_req_id=?`, arID, id); err != nil {
		return "", err
	}
	if err := s.Eng.Submit(s.actor(a), arID); err != nil {
		return "", err
	}
	st := "pending"
	req, _ := s.Eng.GetRequest(arID)
	if req.Status == approval.StatusApproved {
		st = "approved"
	} else if req.Status == approval.StatusInProgress {
		st = "pending"
	}
	if _, err := s.DB.Exec(`UPDATE leave_requests SET status=? WHERE leave_req_id=? AND status='draft'`, st, id); err != nil {
		return "", err
	}
	return id, nil
}

func computeDays(in Input, holidays []string) (days []string, minutes int, err error) {
	policy := leavecalc.Policy{WorkMinutesPerDay: leavecalc.DefaultWorkMinutesPerDay}
	switch in.PeriodMode {
	case hwpx.LeavePeriodHours:
		days = []string{in.StartDate}
		clock := 0
		if in.TypeKey == leavecalc.TypeHalf {
			clock = leavecalc.DefaultHalfDayMinutes
		} else if in.StartTime != "" && in.EndTime != "" {
			clock, err = leavecalc.ClockWorkMinutes(in.StartTime, in.EndTime)
			if err != nil {
				return nil, 0, err
			}
		}
		minutes, err = leavecalc.DeductMinutes(in.TypeKey, 1, clock, policy)
		return days, minutes, err
	case hwpx.LeavePeriodSwap:
		days = []string{in.StartDate}
		return days, 0, nil
	default:
		days, err = leavecalc.BusinessDatesISO(in.StartDate, in.EndDate, holidays)
		if err != nil {
			return nil, 0, err
		}
		if len(days) == 0 {
			return nil, 0, fmt.Errorf("영업일이 없습니다")
		}
		minutes, err = leavecalc.DeductMinutes(in.TypeKey, len(days), 0, policy)
		return days, minutes, err
	}
}

func (s *Service) assertNoOverlap(userID string, days []string) error {
	for _, d := range days {
		var n int
		_ = s.DB.QueryRow(`SELECT COUNT(*) FROM leave_request_days d
			JOIN leave_requests r ON r.leave_req_id=d.leave_req_id
			WHERE r.user_id=? AND r.status IN ('pending','approved') AND d.leave_date=?`, userID, d).Scan(&n)
		if n > 0 {
			return fmt.Errorf("%s 에 이미 신청이 있습니다", d)
		}
		_ = s.DB.QueryRow(`SELECT COUNT(*) FROM staff_leaves WHERE user_id=? AND leave_date=?`, userID, d).Scan(&n)
		if n > 0 {
			return fmt.Errorf("%s 에 이미 연차가 있습니다", d)
		}
	}
	return nil
}

func (s *Service) holidayDates() ([]string, error) {
	rows, err := s.DB.Query(`SELECT holiday_date FROM holidays`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Service) docPrefix(orgID string) string {
	var p string
	_ = s.DB.QueryRow(`SELECT doc_prefix FROM leave_policies WHERE org_id=?`, orgID).Scan(&p)
	if strings.TrimSpace(p) == "" {
		return leavecalc.DefaultDocPrefix
	}
	return p
}

func (s *Service) profilePhone(userID string) string {
	var p string
	_ = s.DB.QueryRow(`SELECT COALESCE(phone,'') FROM employee_profiles WHERE user_id=?`, userID).Scan(&p)
	return strings.TrimSpace(p)
}

type leaveRowQuery interface {
	QueryRow(query string, args ...any) *sql.Row
}

func (s *Service) Get(id string) (*Request, error) {
	return s.getOn(s.DB, id)
}

func (s *Service) getOn(q leaveRowQuery, id string) (*Request, error) {
	row := q.QueryRow(`SELECT r.leave_req_id, r.org_id, r.user_id, r.doc_no, r.type_key, COALESCE(r.type_note,''),
		r.period_mode, r.start_date, r.end_date, COALESCE(r.start_time,''), COALESCE(r.end_time,''), COALESCE(r.half_part,''),
		r.work_minutes, COALESCE(r.swap_date,''), COALESCE(r.swap_state,''), r.reason, COALESCE(r.destination,''),
		COALESCE(r.contact_phone,''), COALESCE(r.deputy_user_id,''), COALESCE(du.full_name,''),
		COALESCE(r.approver_deputy_user_id,''), COALESCE(r.approval_request_id,''), r.status, IFNULL(r.created_at,''),
		COALESCE(NULLIF(TRIM(u.full_name),''), u.username, ''),
		COALESCE(r.deduct_minutes,0), COALESCE(r.absence_minutes,0), COALESCE(r.absence_consent,0),
		COALESCE(r.shortage_mode,'absence'), COALESCE(r.advance_minutes,0),
		COALESCE(r.cancel_request_id,''), COALESCE(r.cancel_reason,''), COALESCE(r.cancel_requested_at,''),
		COALESCE(r.cancel_by,''), COALESCE(r.cancelled_at,''), COALESCE(r.cancel_kind,'')
		FROM leave_requests r
		LEFT JOIN users u ON u.user_id=r.user_id
		LEFT JOIN users du ON du.user_id=r.deputy_user_id
		WHERE r.leave_req_id=?`, id)
	var r Request
	var consent int
	err := row.Scan(&r.LeaveReqID, &r.OrgID, &r.UserID, &r.DocNo, &r.TypeKey, &r.TypeNote, &r.PeriodMode,
		&r.StartDate, &r.EndDate, &r.StartTime, &r.EndTime, &r.HalfPart, &r.WorkMinutes, &r.SwapDate, &r.SwapState,
		&r.Reason, &r.Destination, &r.Phone, &r.DeputyUserID, &r.DeputyName, &r.ApproverDeputyUserID,
		&r.ApprovalRequestID, &r.Status, &r.CreatedAt, &r.AuthorName,
		&r.DeductMinutes, &r.AbsenceMinutes, &consent, &r.ShortageMode, &r.AdvanceMinutes,
		&r.CancelRequestID, &r.CancelReason, &r.CancelRequestedAt, &r.CancelBy, &r.CancelledAt, &r.CancelKind)
	r.AbsenceConsent = consent != 0
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Service) ListMine(orgID, userID string) ([]Request, error) {
	rows, err := s.DB.Query(`SELECT r.leave_req_id, r.org_id, r.user_id, r.doc_no, r.type_key, COALESCE(r.type_note,''),
		r.period_mode, r.start_date, r.end_date, COALESCE(r.start_time,''), COALESCE(r.end_time,''), COALESCE(r.half_part,''),
		r.work_minutes, COALESCE(r.swap_date,''), COALESCE(r.swap_state,''), r.reason, COALESCE(r.destination,''),
		COALESCE(r.contact_phone,''), COALESCE(r.deputy_user_id,''), COALESCE(du.full_name,''),
		COALESCE(r.approver_deputy_user_id,''), COALESCE(r.approval_request_id,''), r.status, IFNULL(r.created_at,''),
		COALESCE(NULLIF(TRIM(u.full_name),''), u.username, ''),
		COALESCE(r.deduct_minutes,0), COALESCE(r.absence_minutes,0), COALESCE(r.absence_consent,0)
		FROM leave_requests r
		LEFT JOIN users u ON u.user_id=r.user_id
		LEFT JOIN users du ON du.user_id=r.deputy_user_id
		WHERE r.org_id=? AND r.user_id=?
		ORDER BY r.created_at DESC`, orgID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		var r Request
		var consent int
		if err := rows.Scan(&r.LeaveReqID, &r.OrgID, &r.UserID, &r.DocNo, &r.TypeKey, &r.TypeNote, &r.PeriodMode,
			&r.StartDate, &r.EndDate, &r.StartTime, &r.EndTime, &r.HalfPart, &r.WorkMinutes, &r.SwapDate, &r.SwapState,
			&r.Reason, &r.Destination, &r.Phone, &r.DeputyUserID, &r.DeputyName, &r.ApproverDeputyUserID,
			&r.ApprovalRequestID, &r.Status, &r.CreatedAt, &r.AuthorName,
			&r.DeductMinutes, &r.AbsenceMinutes, &consent); err != nil {
			return nil, err
		}
		r.AbsenceConsent = consent != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) OrgMembers(orgID string) ([]model.User, error) {
	rows, err := s.DB.Query(`SELECT user_id, COALESCE(username,''), COALESCE(full_name,'') FROM users
		WHERE org_id=? AND COALESCE(is_active,1)=1 ORDER BY full_name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.User
	for rows.Next() {
		var u model.User
		if err := rows.Scan(&u.UserID, &u.Username, &u.FullName); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Service) SyncStatus(leaveID, status string) error {
	_, err := s.DB.Exec(`UPDATE leave_requests SET status=? WHERE leave_req_id=?`, status, leaveID)
	return err
}

// finishCancelTx 95-234: 직접 취소·결재 취소가 함께 쓰는 마무리. 한 트랜잭션에서
// ① 원장 복구(RestoreApproved: 차감·결근·업무 시스템 휴가 반영 해제) ② 상태 cancelled + 처리자·일시·종류 기록
// ③ 이 문서에서 생긴 결재 대결 지정 해제. 문서·차감 이력은 지우지 않는다. 이미 취소된 문서는 아무 일도 하지 않는다.
func (s *Service) finishCancelTx(tx *sql.Tx, req *Request, by, kind, reason string) (expiredMin int, err error) {
	if req.Status == "cancelled" {
		return 0, nil
	}
	expiredMin, err = s.ledger().RestoreApprovedExpired(tx, req.UserID, req.LeaveReqID)
	if err != nil {
		return 0, err
	}
	now := s.now().Format("2006-01-02 15:04:05")
	if _, err = tx.Exec(`UPDATE leave_requests SET status='cancelled', cancel_by=?, cancelled_at=?, cancel_kind=?,
		cancel_reason=CASE WHEN ?<>'' THEN ? ELSE cancel_reason END WHERE leave_req_id=?`,
		by, now, kind, reason, reason, req.LeaveReqID); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(`DELETE FROM approval_delegations WHERE leave_req_id=? AND source=?`, req.LeaveReqID, approval.SrcLeave); err != nil {
		return 0, err
	}
	s.QueueDocTx(tx, req.LeaveReqID, DocCancelled) // 95-235: 취소본 보관 대기(원본 승인본은 그대로 둔다)
	return expiredMin, nil
}

// AdminCancel 95-234: 관리자 직접 취소. 결재 없이 즉시 취소하되 문서는 보존한다.
// 권한(조직관리자·경영지원팀 관리자·vsadmin)은 호출하는 쪽이 판단한다. 승인(approved) 문서만 대상이고,
// 진행 중이던 취소 결재 요청은 같은 트랜잭션에서 종료한다. 반환: 만료돼 복구되지 않은 분.
func (s *Service) AdminCancel(a approval.Actor, leaveID, reason string, confirmPast bool) (int, error) {
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) < 5 {
		return 0, fmt.Errorf("취소 사유를 5자 이상 입력하세요")
	}
	req, err := s.Get(leaveID)
	if err != nil || req == nil {
		return 0, fmt.Errorf("신청서가 없다")
	}
	switch req.Status {
	case "cancelled":
		return 0, fmt.Errorf("이미 취소된 문서다")
	case "approved":
	default:
		return 0, fmt.Errorf("승인된 문서만 직접 취소할 수 있다. 결재 중인 문서는 회수·반려로 처리하세요")
	}
	if s.IsPast(req) && !confirmPast {
		return 0, fmt.Errorf("%s. 확인란에 체크해야 취소할 수 있다", PastCancelNotice)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	if req.CancelRequestID != "" {
		if err := s.Eng.CloseRequestTx(tx, req.CancelRequestID, a.UserID); err != nil {
			return 0, err
		}
	}
	exp, err := s.finishCancelTx(tx, req, a.UserID, "admin", reason)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return exp, nil
}

func (s *Service) CancelApproved(leaveID string) error {
	req, err := s.Get(leaveID)
	if err != nil || req == nil {
		return fmt.Errorf("신청서가 없다")
	}
	if req.Status != "approved" {
		return s.SyncStatus(leaveID, "cancelled")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := s.finishCancelTx(tx, req, req.UserID, "approval", ""); err != nil {
		return err
	}
	return tx.Commit()
}

// FirstLeaveDate 휴가 첫날(맞교대는 휴가일). 일자 행이 없으면 시작일.
func (s *Service) FirstLeaveDate(req *Request) string {
	var d string
	_ = s.DB.QueryRow(`SELECT COALESCE(MIN(leave_date),'') FROM leave_request_days WHERE leave_req_id=?`, req.LeaveReqID).Scan(&d)
	if d == "" {
		d = req.StartDate
	}
	return d
}

// CancelBlockReason 승인된 문서를 취소 신청할 수 없는 이유. 가능하면 빈 문자열.
func (s *Service) CancelBlockReason(req *Request) string {
	switch {
	case req == nil:
		return "신청서가 없다"
	case req.Status != "approved":
		return "승인된 문서만 취소 신청할 수 있다. 결재 전 문서는 회수하세요"
	case req.CancelRequestID != "":
		return "이미 취소 결재가 진행 중이다"
	}
	return ""
}

// IsPast 95-234: 휴가 첫날이 오늘보다 앞선 문서. 지난 문서도 취소할 수 있지만 「실제로 사용하지 않았음」 확인이 필요하다.
func (s *Service) IsPast(req *Request) bool {
	return req != nil && s.FirstLeaveDate(req) < s.now().Format("2006-01-02")
}

// PastCancelNotice 지난 휴가 취소 시 보이는 확인 문구.
const PastCancelNotice = "이미 지난 휴가입니다. 실제로 휴가를 사용하지 않았을 때만 취소하세요"

// RequestCancel 승인된 근태허가원의 취소를 같은 결재 라인으로 상신한다(95-233).
// 승인되기 전에는 차감이 유지되고, 승인되면 잔여가 복원된다. 반려·회수되면 원 문서는 그대로다.
func (s *Service) RequestCancel(a approval.Actor, leaveID, reason string, confirmPast bool) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return fmt.Errorf("취소 사유를 입력하세요")
	}
	req, err := s.Get(leaveID)
	if err != nil || req == nil {
		return fmt.Errorf("신청서가 없다")
	}
	if req.UserID != a.UserID {
		return fmt.Errorf("본인 문서만 취소 신청할 수 있다")
	}
	if msg := s.CancelBlockReason(req); msg != "" {
		return fmt.Errorf("%s", msg)
	}
	if s.IsPast(req) && !confirmPast {
		return fmt.Errorf("%s. 확인란에 체크해야 취소 신청할 수 있다", PastCancelNotice)
	}
	arID, err := s.Eng.CreateDraft(req.OrgID, approval.DocLeaveCancel, req.LeaveReqID, a.UserID, "근태허가원 취소 "+req.DocNo)
	if err != nil {
		return err
	}
	now := s.now().Format("2006-01-02 15:04:05")
	if _, err := s.DB.Exec(`UPDATE leave_requests SET cancel_request_id=?, cancel_reason=?, cancel_requested_at=? WHERE leave_req_id=? AND status='approved' AND COALESCE(cancel_request_id,'')=''`,
		arID, reason, now, req.LeaveReqID); err != nil {
		return err
	}
	if err := s.Eng.Submit(s.actor(a), arID); err != nil {
		_, _ = s.DB.Exec(`UPDATE leave_requests SET cancel_request_id=NULL, cancel_reason=NULL, cancel_requested_at=NULL WHERE leave_req_id=?`, req.LeaveReqID)
		return err
	}
	return nil
}

// ClearCancel 취소 결재가 반려·회수되면 대기 표시를 지운다. 원 문서(승인)와 차감은 그대로다.
func (s *Service) ClearCancel(leaveID string) error {
	_, err := s.DB.Exec(`UPDATE leave_requests SET cancel_request_id=NULL WHERE leave_req_id=?`, leaveID)
	return err
}

func (s *Service) SnapshotJSON(leaveID string) (title, snap string, err error) {
	req, err := s.Get(leaveID)
	if err != nil || req == nil {
		return "", "", fmt.Errorf("신청서가 없다")
	}
	sn := snapshotFrom(req, s.now())
	b, err := json.Marshal(sn)
	if err != nil {
		return "", "", err
	}
	return "근태허가원 " + req.DocNo, string(b), nil
}

func snapshotFrom(req *Request, now time.Time) Snapshot {
	written := fmt.Sprintf("%d년 %02d월 %02d일", now.Year(), int(now.Month()), now.Day())
	stamp := fmt.Sprintf("%02d/%02d", int(now.Month()), now.Day())
	sn := Snapshot{
		LeaveReqID: req.LeaveReqID, DocNo: req.DocNo, WrittenOn: written, Author: req.AuthorName,
		TypeKey: req.TypeKey, TypeNote: req.TypeNote, PeriodMode: req.PeriodMode,
		Reason: req.Reason, Destination: req.Destination, Phone: req.Phone, Deputy: req.DeputyName,
		AuthorStampDate: stamp, StartDate: req.StartDate, EndDate: req.EndDate, HalfPart: req.HalfPart,
	}
	switch req.PeriodMode {
	case hwpx.LeavePeriodHours:
		t, _ := time.Parse("2006-01-02", req.StartDate)
		sn.HourYear, sn.HourMonth, sn.HourDay = t.Format("2006"), t.Format("01"), t.Format("02")
		sn.HourStart, sn.HourEnd = req.StartTime, req.EndTime
		if req.TypeKey == leavecalc.TypeHalf {
			sn.HourStart, sn.HourEnd = req.StartTime, req.EndTime
			sn.HourCount = "4"
		} else if req.StartTime != "" && req.EndTime != "" {
			if m, err := leavecalc.ClockWorkMinutes(req.StartTime, req.EndTime); err == nil {
				sn.HourCount = fmt.Sprintf("%d", (m+30)/60)
				if m%60 != 0 {
					sn.HourCount = fmt.Sprintf("%.1f", float64(m)/60)
				}
			}
		}
	case hwpx.LeavePeriodDays:
		st, _ := time.Parse("2006-01-02", req.StartDate)
		en, _ := time.Parse("2006-01-02", req.EndDate)
		sn.DayStart = fmt.Sprintf("%d년 %02d월 %02d일", st.Year(), int(st.Month()), st.Day())
		sn.DayEnd = fmt.Sprintf("%02d월 %02d일", int(en.Month()), en.Day())
		n := 1
		if req.WorkMinutes > 0 {
			n = req.WorkMinutes / leavecalc.DefaultWorkMinutesPerDay
			if n < 1 {
				n = 1
			}
		}
		sn.DayCount = fmt.Sprintf("%d", n)
	case hwpx.LeavePeriodSwap:
		sn.SwapDate = req.SwapDate
		sn.SwapWorked = req.SwapState == "worked"
		sn.SwapScheduled = req.SwapState == "scheduled"
	}
	return sn
}

func PermitInput(sn Snapshot, approveStamp, approveMark string) hwpx.LeavePermitInput {
	return hwpx.LeavePermitInput{
		DocNo: sn.DocNo, WrittenOn: sn.WrittenOn, Author: sn.Author,
		TypeKey: sn.TypeKey, TypeNote: sn.TypeNote, PeriodMode: sn.PeriodMode,
		HourYear: sn.HourYear, HourMonth: sn.HourMonth, HourDay: sn.HourDay,
		HourStart: sn.HourStart, HourEnd: sn.HourEnd, HourCount: sn.HourCount,
		DayStart: sn.DayStart, DayEnd: sn.DayEnd, DayCount: sn.DayCount,
		SwapDate: sn.SwapDate, SwapWorked: sn.SwapWorked, SwapScheduled: sn.SwapScheduled,
		Reason: sn.Reason, Destination: sn.Destination, Phone: sn.Phone, Deputy: sn.Deputy,
		AuthorStampDate: sn.AuthorStampDate, ApproveStampDate: approveStamp, ApproveMark: approveMark,
	}
}

func ParseSnapshot(raw string) (Snapshot, error) {
	var sn Snapshot
	err := json.Unmarshal([]byte(raw), &sn)
	return sn, err
}

func nullEmpty(s string) interface{} {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return s
}

func staffKind(typeKey, halfPart string) (string, bool) {
	switch typeKey {
	case leavecalc.TypeAnnual, leavecalc.TypeMonthly, leavecalc.TypeVacation:
		return model.LeaveKindAnnual, true
	case leavecalc.TypeHalf:
		if halfPart == "pm" {
			return model.LeaveKindHalfPM, true
		}
		return model.LeaveKindHalfAM, true
	default:
		return "", false
	}
}
