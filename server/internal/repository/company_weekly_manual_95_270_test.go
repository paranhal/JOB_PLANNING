package repository

import (
	"time"

	"customer-support/internal/model"
)

// buildDraftManual 95-270 이전(자동 가상 행 없음) 동작. 미포함 판정 층의 기존 시험이 쓴다.
func (r *StatsRepo) buildDraftManual(anchor time.Time, orgID string) (model.CompanyWeeklyDraft, error) {
	return r.buildCompanyWeeklyDraftOrg(anchor, orgID, false)
}
