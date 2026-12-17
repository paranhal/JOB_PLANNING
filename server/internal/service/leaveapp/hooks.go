package leaveapp

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"customer-support/internal/service/approval"
	"customer-support/internal/service/leavecalc"
)

func (s *Service) Snapshot(tx *sql.Tx, docType, docID string) (string, string, error) {
	if docType == approval.DocLeaveCancel {
		req, err := s.getOn(tx, docID)
		if err != nil || req == nil {
			return "", "", fmt.Errorf("신청서가 없다")
		}
		b, err := json.Marshal(snapshotFrom(req, s.now()))
		if err != nil {
			return "", "", err
		}
		return "근태허가원 취소 " + req.DocNo, string(b), nil
	}
	if docType != approval.DocLeave {
		return docType + " " + docID, `{"doc_id":"` + docID + `"}`, nil
	}
	req, err := s.getOn(tx, docID)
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

func (s *Service) AfterApproved(tx *sql.Tx, req approval.Request) error {
	if req.DocType == approval.DocLeaveCancel {
		if tx == nil {
			return fmt.Errorf("tx")
		}
		leave, err := s.getOn(tx, req.DocID)
		if err != nil || leave == nil {
			return fmt.Errorf("신청서가 없다")
		}
		if leave.Status != "approved" {
			return fmt.Errorf("승인된 문서만 취소할 수 있다")
		}
		// 95-234: 취소 결재가 마무리되면 직접 취소와 같은 마무리(복구·상태·처리 정보·대결 해제)를 자동으로 한다.
		_, err = s.finishCancelTx(tx, leave, leave.UserID, "approval", "")
		return err
	}
	if req.DocType != approval.DocLeave {
		return nil
	}
	if tx == nil {
		return fmt.Errorf("tx")
	}
	leave, err := s.getOn(tx, req.DocID)
	if err != nil || leave == nil {
		return fmt.Errorf("신청서가 없다")
	}
	if _, err := tx.Exec(`UPDATE leave_requests SET status='approved' WHERE leave_req_id=?`, leave.LeaveReqID); err != nil {
		return err
	}
	s.QueueDocTx(tx, leave.LeaveReqID, DocApproved) // 95-235: 승인본 HWPX 보관 대기(생성은 커밋 후 백그라운드)
	asOf := leave.StartDate
	if asOf == "" {
		asOf = s.now().Format("2006-01-02")
	}
	// 95-279: 선사용 문서는 신청 때의 계획이 아니라 승인 직전의 잔여로 다시 나눈다.
	// 같은 직원의 선사용 문서가 연달아 승인돼도 차감은 남은 만큼만, 나머지는 선사용으로 기록해 승인이 막히지 않는다.
	deductMin, advMin := leave.DeductMinutes, leave.AdvanceMinutes
	if leave.ShortageMode == leavecalc.ShortageAdvance && (leave.DeductMinutes > 0 || leave.AdvanceMinutes > 0) {
		need := leave.DeductMinutes + leave.AdvanceMinutes
		bal, err := s.ledger().BalanceOnExcept(tx, leave.UserID, asOf, leave.LeaveReqID)
		if err != nil {
			return err
		}
		avail := bal.AvailableMinutes
		if avail < 0 {
			avail = 0
		}
		deductMin, advMin = leavecalc.SplitNeed(need, avail)
		if deductMin != leave.DeductMinutes || advMin != leave.AdvanceMinutes {
			if _, err := tx.Exec(`UPDATE leave_requests SET deduct_minutes=?, advance_minutes=? WHERE leave_req_id=?`, deductMin, advMin, leave.LeaveReqID); err != nil {
				return err
			}
		}
	}
	if err := s.ledger().ConsumeApproved(tx, leave.UserID, leave.LeaveReqID, asOf, deductMin); err != nil {
		return err
	}
	if err := s.ledger().ConvertAbsence(tx, leave.UserID, leave.LeaveReqID, leave.AbsenceMinutes, "연차 부족분 결근"); err != nil {
		return err
	}
	if advMin > 0 { // 95-277: 마이너스(선사용) 기록
		if err := s.ledger().RecordAdvance(tx, leave.UserID, leave.LeaveReqID, "leave", "연차 선사용", advMin, leave.UserID); err != nil {
			return err
		}
	}
	kind, ok := staffKind(leave.TypeKey, leave.HalfPart)
	if ok {
		rows, err := tx.Query(`SELECT leave_date FROM leave_request_days WHERE leave_req_id=?`, leave.LeaveReqID)
		if err != nil {
			return err
		}
		var dates []string
		for rows.Next() {
			var d string
			if err := rows.Scan(&d); err != nil {
				rows.Close()
				return err
			}
			dates = append(dates, d)
		}
		rows.Close()
		for _, d := range dates {
			lid := "LV-" + strings.ReplaceAll(fmt.Sprintf("%s%s", leave.LeaveReqID, d), "-", "")
			if len(lid) > 64 {
				lid = "LV-" + d + "-" + leave.LeaveReqID[len(leave.LeaveReqID)-8:]
			}
			// 95-234 §5-4: 같은 날짜에 이미 반영된 행이 있으면 원본을 구분한다.
			//  - 같은 문서에서 생긴 행: 건너뛴다(승인이 막히지 않게).
			//  - 다른 문서·직접 입력 행: 사유를 알려 주고 승인을 롤백한다(조용히 덮어쓰지 않는다).
			var exSrc, exNote string
			qerr := tx.QueryRow(`SELECT COALESCE(source_request_id,''), COALESCE(note,'') FROM staff_leaves WHERE user_id=? AND leave_date=?`, leave.UserID, d).Scan(&exSrc, &exNote)
			if qerr == nil {
				if exSrc == leave.LeaveReqID {
					continue
				}
				who := exNote
				if who == "" {
					who = "직접 입력한 연차"
				}
				return fmt.Errorf("%s 에 이미 다른 휴가가 있어 승인할 수 없다(%s). 해당 휴가를 정리한 뒤 다시 승인하세요", d, who)
			}
			if qerr != sql.ErrNoRows {
				return qerr
			}
			if _, err := tx.Exec(`INSERT INTO staff_leaves(leave_id, user_id, leave_date, leave_kind, note, created_by, source_request_id)
				VALUES (?,?,?,?,?,?,?)`, lid, leave.UserID, d, kind, leave.DocNo+" "+typeLabel(leave.TypeKey), leave.UserID, leave.LeaveReqID); err != nil {
				return err
			}
		}
	}
	if strings.TrimSpace(leave.ApproverDeputyUserID) == "" {
		return nil
	}
	p, err := s.Eng.GetPolicyTx(tx, leave.OrgID)
	if err != nil {
		return err
	}
	if !p.DelegWithLeave {
		return nil
	}
	head, err := s.Eng.LeaveApproverTx(tx, leave.OrgID)
	if err != nil || head == "" || head != leave.UserID {
		return nil
	}
	id := "AD" + leave.LeaveReqID
	start, end := leave.StartDate, leave.EndDate
	if leave.PeriodMode == "swap" && leave.SwapDate != "" {
		start, end = leave.SwapDate, leave.SwapDate
	}
	_, err = tx.Exec(`INSERT INTO approval_delegations(
		delegation_id, org_id, from_user_id, to_user_id, start_date, end_date, source, leave_req_id, created_by)
		VALUES (?,?,?,?,?,?,?,?,?)`,
		id, leave.OrgID, head, leave.ApproverDeputyUserID, start, end, approval.SrcLeave, leave.LeaveReqID, leave.UserID)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "overlap") {
			return fmt.Errorf("기간이 겹치는 지정이 있다")
		}
		return err
	}
	return nil
}
