package repository

import (
	"strings"
	"time"

	"customer-support/internal/model"
)

// 95-270 5-5: 조직별 「입력 업무 N ↔ 보고서 반영 M ↔ 미반영 K」 진단. M + K = N 이 항상 성립한다(건마다 사유 하나).

type WeeklyCoverageItem struct {
	TaskID, Title, Reason string
}

type WeeklyCoverage struct {
	OrgID        string
	N, M, K      int
	Reflected    int            // M 중 보고서 줄로 확인된 건(줄 키)
	ByReason     map[string]int // 미반영 사유별
	NotReflected []WeeklyCoverageItem
}

const (
	CoverageReasonTest      = "유형·출처 제외(테스트)"
	CoverageReasonSource    = "유형·출처 제외(AS·점검·영업활동은 별도 집계)"
	CoverageReasonNoRow     = "사업 보고서 행 없음"
	CoverageReasonNoProject = "사업 없음"
	CoverageReasonPending   = "사업 연결 확인 대기"
)

// WeeklyCoverageFor 실적 주(완료 업무)의 입력 건수와 반영 여부를 센다. 실제 보고서 초안과 같은 산식으로 판정한다.
func (r *StatsRepo) WeeklyCoverageFor(anchor time.Time, orgID string) (WeeklyCoverage, error) {
	orgID, err := reportOrgID(orgID)
	if err != nil {
		return WeeklyCoverage{}, err
	}
	draft, err := r.BuildCompanyWeeklyDraftOrg(anchor, orgID)
	if err != nil {
		return WeeklyCoverage{}, err
	}
	un := map[string]model.CompanyWeeklyUnassigned{}
	for _, u := range draft.Unassigned {
		un[strings.TrimSpace(u.ID)] = u
	}
	lineKeys := map[string]bool{}
	for _, row := range draft.Rows {
		for _, l := range row.AutoDone {
			lineKeys[l.Key] = true
		}
	}
	orgSQL, orgArgs, err := AppendOrgSQL("t", orgID)
	if err != nil {
		return WeeklyCoverage{}, err
	}
	p := draft.Period
	rows, err := r.db.Query(`SELECT t.task_id, COALESCE(t.title,''), COALESCE(t.source_type,''), COALESCE(t.is_test,0)
		FROM work_tasks t
		WHERE t.status='complete' AND TRIM(COALESCE(t.complete_date,'')) != ''
		  AND date(t.complete_date) >= date(?) AND date(t.complete_date) < date(?)`+orgSQL+`
		ORDER BY t.complete_date, t.task_id`, append([]interface{}{p.PrevFrom, p.PrevToEx}, orgArgs...)...)
	if err != nil {
		return WeeklyCoverage{}, err
	}
	defer rows.Close()
	out := WeeklyCoverage{OrgID: orgID, ByReason: map[string]int{}}
	for rows.Next() {
		var id, title, src string
		var test int
		if err := rows.Scan(&id, &title, &src, &test); err != nil {
			return out, err
		}
		out.N++
		reason := ""
		switch {
		case test == 1:
			reason = CoverageReasonTest
		case src == "as" || src == "maintenance" || src == "sales_activity":
			reason = CoverageReasonSource
		default:
			if u, ok := un[id]; ok {
				switch u.Reason {
				case model.UnassignedReasonNoProject:
					reason = CoverageReasonNoProject
				case model.UnassignedReasonMatchPending:
					reason = CoverageReasonPending
				default:
					reason = CoverageReasonNoRow
				}
			}
		}
		if reason != "" {
			out.K++
			out.ByReason[reason]++
			out.NotReflected = append(out.NotReflected, WeeklyCoverageItem{TaskID: id, Title: title, Reason: reason})
			continue
		}
		out.M++
		if lineKeys["task:"+id] || lineKeys["prog:"+id] {
			out.Reflected++
		}
	}
	return out, rows.Err()
}
