package handler

import (
	"fmt"
	"strings"

	"customer-support/internal/service/approval"
	"customer-support/internal/service/leaveapp"
)

// 95-272: 「결재할 문서」 화면용 표시값. 영문 상태값을 직접 내보내지 않는다.

type approvalStepView struct {
	StepNo    int
	Name      string
	Label     string // 대기/승인/반려/…
	Mode      string // 대결·긴급승인 표시(없으면 빈 문자열)
	ActedDate string
	Current   bool
	Tone      string // badge 색
}

func stepStatusLabel(status string) (label, tone string) {
	switch status {
	case approval.StepApproved:
		return "승인", "badge-success"
	case approval.StepRejected:
		return "반려", "badge-danger"
	case approval.StepPending:
		return "대기", "badge-warning"
	case approval.StepSkipped:
		return "건너뜀", "badge-neutral"
	default:
		return "예정", "badge-neutral"
	}
}

func stepModeLabel(mode string) string {
	switch mode {
	case approval.ModeDelegate:
		return "대결"
	case approval.ModeAdminEmergency:
		return "긴급승인"
	}
	return ""
}

func (h *LeaveHandler) approvalStepViews(steps []approval.Step) []approvalStepView {
	out := make([]approvalStepView, 0, len(steps))
	for _, s := range steps {
		who := s.ApproverID
		if strings.TrimSpace(s.ActedBy) != "" {
			who = s.ActedBy
		}
		label, tone := stepStatusLabel(s.Status)
		out = append(out, approvalStepView{
			StepNo: s.StepNo, Name: h.svc.UserName(who), Label: label, Tone: tone,
			Mode: stepModeLabel(s.ActMode), ActedDate: leaveapp.FormatStampDate(s.ActedAt),
			Current: s.Status == approval.StepPending,
		})
	}
	return out
}

// leavePeriodText 기간 한 줄. 시간이 있을 때만 시각을 붙인다.
func leavePeriodText(r *leaveapp.Request) string {
	if r == nil {
		return ""
	}
	p := r.StartDate
	if r.EndDate != "" && r.EndDate != r.StartDate {
		p += " ~ " + r.EndDate
	}
	st, et := strings.TrimSpace(r.StartTime), strings.TrimSpace(r.EndTime)
	switch {
	case st != "" && et != "":
		p += " " + st + "~" + et
	case st != "":
		p += " " + st + "~"
	}
	return p
}

// leaveWorkText 시간 합계(시간 단위 신청일 때만).
func leaveWorkText(r *leaveapp.Request) string {
	if r == nil || r.WorkMinutes <= 0 || r.PeriodMode != "hours" {
		return ""
	}
	h, m := r.WorkMinutes/60, r.WorkMinutes%60
	if m == 0 {
		return fmt.Sprintf("%d시간", h)
	}
	return fmt.Sprintf("%d시간 %d분", h, m)
}

func leaveSwapText(r *leaveapp.Request) string {
	if r == nil || strings.TrimSpace(r.SwapDate) == "" {
		return ""
	}
	state := ""
	switch r.SwapState {
	case "worked":
		state = " (기근무)"
	case "scheduled":
		state = " (근무 예정)"
	}
	return r.SwapDate + state
}

// leaveInboxSummary 결재함 목록 한 줄: 「반차 · 2026-12-16 09:00~14:00」.
func (h *LeaveHandler) leaveInboxSummary(r approval.Request) string {
	if r.DocType != approval.DocLeave && r.DocType != approval.DocLeaveCancel {
		return ""
	}
	l, err := h.svc.Get(r.DocID)
	if err != nil || l == nil {
		return ""
	}
	return typeLabel(l.TypeKey) + " · " + leavePeriodText(l)
}

type inboxRow struct {
	approval.Request
	Summary string
}

func (r inboxRow) Kind() string {
	switch r.DocType {
	case approval.DocLeave:
		return "근태허가원"
	case approval.DocLeaveCancel:
		return "휴가 취소"
	}
	return r.DocType
}

func (r inboxRow) StatusText() string {
	if r.Status == approval.StatusInProgress {
		return "결재 중"
	}
	return r.Status
}
