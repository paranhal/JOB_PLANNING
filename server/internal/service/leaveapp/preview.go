package leaveapp

import (
	"fmt"

	"customer-support/internal/service/leavecalc"
	"customer-support/internal/service/leaveledger"
)

type Preview struct {
	Registered   bool   `json:"registered"`
	Measurable   bool   `json:"measurable"`
	RemainLabel  string `json:"remain_label"`
	AfterLabel   string `json:"after_label"`
	NeedLabel    string `json:"need_label"`
	AbsenceLabel string `json:"absence_label"`
	Shortage     bool   `json:"shortage"`
	Message      string `json:"message"`
	Deducts      bool   `json:"deducts"`
	// 95-280: 사용 가능(예정·결재 중 제외)과 예정
	AvailableLabel string `json:"available_label"`
	ScheduledLabel string `json:"scheduled_label"`
}

func (s *Service) Preview(userID string, in Input) (Preview, error) {
	asOf := in.StartDate
	if asOf == "" {
		asOf = s.now().Format("2006-01-02")
	}
	sn, err := s.ledger().Snapshot(userID, asOf)
	if err != nil {
		return Preview{}, err
	}
	out := Preview{
		Registered:     sn.Registered,
		Measurable:     sn.Measurable,
		RemainLabel:    sn.RemainLabel,
		AfterLabel:     afterDefault(sn),
		Deducts:        leavecalc.DeductsBalance(in.TypeKey),
		AvailableLabel: sn.AvailableLabel,
		ScheduledLabel: sn.ScheduledLabel,
	}
	if in.TypeKey == "" {
		return out, nil
	}
	holidays, err := s.holidayDates()
	if err != nil {
		return Preview{}, err
	}
	in, nerr := Normalize(in)
	if nerr != nil {
		out.Message = nerr.Error()
		return out, nil
	}
	_, minutes, err := computeDays(in, holidays)
	if err != nil {
		out.Message = err.Error()
		return out, nil
	}
	out.NeedLabel = leavecalc.FormatDays(minutes)
	if !out.Deducts || !sn.Measurable {
		out.AfterLabel = afterDefault(sn)
		return out, nil
	}
	avail := sn.Balance.AvailableMinutes
	if avail < 0 {
		avail = 0 // 이미 마이너스면 신청분 전부가 부족분
	}
	deduct, abs := leavecalc.SplitNeed(minutes, avail)
	out.AbsenceLabel = leavecalc.FormatDays(abs)
	out.Shortage = abs > 0
	switch in.ShortageMode {
	case leavecalc.ShortageAdvance: // 95-277: 부족분만큼 잔여가 음수가 된다
		out.AfterLabel = leavecalc.FormatDays(sn.Balance.AvailableMinutes - minutes)
		if out.Shortage {
			out.Message = fmt.Sprintf("부족한 %s은 마이너스(선사용)로 기록되며, 다음 연차가 부여되면 자동 정산됩니다", leavecalc.FormatDays(abs))
		}
	case "":
		out.AfterLabel = leavecalc.FormatDays(sn.Balance.AvailableMinutes - deduct)
		if out.Shortage {
			out.Message = fmt.Sprintf("부족한 %s을 마이너스(선사용) 또는 결근 처리 중 어떻게 할지 선택하세요", leavecalc.FormatDays(abs))
		}
	default:
		out.AfterLabel = leavecalc.FormatDays(sn.Balance.AvailableMinutes - deduct)
		if out.Shortage {
			out.Message = fmt.Sprintf("부족한 %s은 결근 처리되어 급여에서 일당이 차감됩니다", leavecalc.FormatDays(abs))
		}
	}
	return out, nil
}

// afterDefault 신청 전 「신청 후 사용 가능」 기본값(측정 가능하면 사용 가능, 아니면 잔여 문구).
func afterDefault(sn leaveledger.Snapshot) string {
	if sn.Measurable && sn.AvailableLabel != "" {
		return sn.AvailableLabel
	}
	return sn.RemainLabel
}

func (s *Service) MySnapshot(userID, asOf string) (leaveledger.Snapshot, error) {
	return s.ledger().Snapshot(userID, asOf)
}
