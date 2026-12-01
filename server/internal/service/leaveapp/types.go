package leaveapp

import "customer-support/internal/service/leavecalc"

type Input struct {
	TypeKey, TypeNote, PeriodMode          string
	StartDate, EndDate, StartTime, EndTime string
	HalfPart                               string
	SwapDate, SwapState                    string
	Reason, Destination, Phone             string
	DeputyUserID, ApproverDeputyUserID     string
	AbsenceConsent                         bool
}

type Request struct {
	LeaveReqID, OrgID, UserID, DocNo string
	TypeKey, TypeNote, PeriodMode    string
	StartDate, EndDate               string
	StartTime, EndTime, HalfPart     string
	WorkMinutes                      int
	SwapDate, SwapState              string
	Reason, Destination, Phone       string
	DeputyUserID, DeputyName         string
	ApproverDeputyUserID             string
	ApprovalRequestID, Status        string
	CreatedAt, AuthorName            string
	DeductMinutes, AbsenceMinutes    int
	AbsenceConsent                   bool
	CancelRequestID, CancelReason    string
	CancelRequestedAt                string
	// 95-234: 취소된 문서의 처리 정보(문서는 삭제하지 않고 status='cancelled' 로 보존한다).
	CancelBy, CancelledAt, CancelKind string
}

type Snapshot struct {
	LeaveReqID, DocNo, WrittenOn, Author string
	TypeKey, TypeNote, PeriodMode        string
	HourYear, HourMonth, HourDay         string
	HourStart, HourEnd, HourCount        string
	DayStart, DayEnd, DayCount           string
	SwapDate                             string
	SwapWorked, SwapScheduled            bool
	Reason, Destination, Phone, Deputy   string
	AuthorStampDate                      string
	StartDate, EndDate, HalfPart         string
}

func typeLabel(key string) string {
	t, ok := leavecalc.TypeByKey(key)
	if !ok {
		return key
	}
	return t.Label
}
