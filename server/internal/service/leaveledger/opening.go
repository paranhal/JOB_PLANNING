package leaveledger

import (
	"fmt"
	"strings"
	"time"

	"customer-support/internal/service/leavecalc"
)

// OpeningInput 경영지원팀이 직접 입력하는 직원별 초기 연차(95-233).
// GrantMin 올해 총 부여, UsedMin 이미 사용한 분. 남은 연차 = GrantMin − UsedMin.
type OpeningInput struct {
	UserID, OrgID, HireDate string
	GrantMin, UsedMin       int
}

type OpeningReport struct {
	Applied, Skipped  int
	SkippedNames      []string
	GrantMin, UsedMin int
}

// ApplyOpening 원장이 아직 없는 직원에게만 초기 연차를 넣는다. 이미 등록된 직원은 건너뛴다(조정은 휴가 관리에서).
// 한 트랜잭션이며 하나라도 검증에 실패하면 아무것도 저장하지 않는다.
func (s *Service) ApplyOpening(rows []OpeningInput, year int, names map[string]string) (OpeningReport, error) {
	var rep OpeningReport
	if year <= 0 {
		year = time.Now().Year()
	}
	start, end := fmt.Sprintf("%d-01-01", year), fmt.Sprintf("%d-12-31", year)
	for _, r := range rows {
		n := names[r.UserID]
		if r.GrantMin <= 0 {
			return rep, fmt.Errorf("%s: 부여 일수를 입력하세요", n)
		}
		if r.UsedMin < 0 {
			return rep, fmt.Errorf("%s: 사용 일수는 0 이상이어야 합니다", n)
		}
		if r.GrantMin%(leavecalc.DefaultWorkMinutesPerDay/2) != 0 || r.UsedMin%(leavecalc.DefaultWorkMinutesPerDay/2) != 0 {
			return rep, fmt.Errorf("%s: 0.5일 단위로 입력하세요", n)
		}
		if h := strings.TrimSpace(r.HireDate); h != "" {
			if _, err := time.Parse("2006-01-02", h); err != nil {
				return rep, fmt.Errorf("%s: 입사일 형식이 올바르지 않습니다(YYYY-MM-DD)", n)
			}
		}
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return rep, err
	}
	defer func() { _ = tx.Rollback() }()
	for _, r := range rows {
		reg, err := s.IsRegistered(tx, r.UserID)
		if err != nil {
			return rep, err
		}
		if reg {
			rep.Skipped++
			rep.SkippedNames = append(rep.SkippedNames, names[r.UserID])
			continue
		}
		if strings.TrimSpace(r.HireDate) != "" {
			if _, _, err := s.FillHireIfEmpty(tx, r.UserID, r.OrgID, r.HireDate); err != nil {
				return rep, err
			}
		}
		if err := s.AddOpeningOn(tx, r.UserID, start, end, r.GrantMin, "1", "초기 연차 입력"); err != nil {
			return rep, err
		}
		if r.UsedMin > 0 {
			req := fmt.Sprintf("OPEN-USED:%s:%d", r.UserID, year)
			if !s.HasConsReq(tx, req) {
				// 95-279: 사용이 부여보다 크면 부여만큼만 소비하고 넘는 분은 선사용(마이너스)으로 기록한다.
				take := r.UsedMin
				if take > r.GrantMin {
					take = r.GrantMin
				}
				if err := s.ConsumeApproved(tx, r.UserID, req, start, take); err != nil {
					return rep, fmt.Errorf("%s: 사용 일수를 반영하지 못했습니다", names[r.UserID])
				}
				if over := r.UsedMin - take; over > 0 {
					if err := s.recordAdvanceNoSettle(tx, r.UserID, "opening", "초기 연차 입력: 사용이 부여보다 큼", over, ""); err != nil {
						return rep, err
					}
				}
			}
		}
		rep.Applied++
		rep.GrantMin += r.GrantMin
		rep.UsedMin += r.UsedMin
	}
	return rep, tx.Commit()
}
