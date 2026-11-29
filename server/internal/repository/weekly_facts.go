package repository

import (
	"sort"
	"strings"
	"time"

	"customer-support/internal/model"
)

// WeeklyFacts 95-250: 주간 업무 보고서와 업무 회의가 같이 쓰는 집계(§3-3 공용 수집 함수).
// 한 조직·한 구간 [From, To](To 포함)의 정기점검·AS·작업·행정·영업 항목을 한 번에 읽는다.
// 완료는 완료일 기준(점검 방문 완료일, AS 접수 완료일시, 업무 완료일), 미완은 구간 끝 시점 기준이며 취소·시험 사업은 제외한다.
type WeeklyFacts struct {
	From, To string
	Items    []model.CompanyWeeklyStatItem
	Names    map[string]string // 사업 ID → 사업명
}

// CollectWeeklyFacts 두 화면이 같은 구간·같은 쿼리로 건수를 만든다. 호출자는 To 를 이미 「오늘로 자른」 값으로 넘긴다.
func (r *StatsRepo) CollectWeeklyFacts(orgID, from, to string) (WeeklyFacts, error) {
	f := WeeklyFacts{From: strings.TrimSpace(from), To: strings.TrimSpace(to), Names: map[string]string{}}
	if f.From == "" || f.To == "" || f.To < f.From {
		return f, nil // 아직 시작 전이거나 구간이 없다
	}
	toT, err := time.ParseInLocation("2006-01-02", f.To, time.Local)
	if err != nil {
		return f, err
	}
	p := model.CompanyWeeklyPeriod{
		PrevFrom: f.From, PrevTo: f.To, EffectiveTo: f.To,
		PrevToEx: toT.AddDate(0, 0, 1).Format("2006-01-02"),
	}
	items, _, err := r.ListCompanyWeeklyStatItems(p, orgID)
	if err != nil {
		return f, err
	}
	f.Items = items
	f.Names = r.factProjectNames(items)
	return f, nil
}

func (r *StatsRepo) factProjectNames(items []model.CompanyWeeklyStatItem) map[string]string {
	out := map[string]string{}
	seen := map[string]bool{}
	var ids []string
	for _, it := range items {
		if id := strings.TrimSpace(it.ProjectID); id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		var name string
		if r.db.QueryRow(`SELECT COALESCE(name,'') FROM work_projects WHERE project_id=?`, id).Scan(&name) == nil {
			out[id] = strings.TrimSpace(name)
		}
	}
	return out
}

// Boxes 사업 하나의 통계 박스(정기점검·AS·작업·행정·영업). projectID 가 빈 값이면 사업 미연결 항목.
func (f WeeklyFacts) Boxes(projectID string) []model.CompanyWeeklyStatBox {
	var bag []model.CompanyWeeklyStatItem
	for _, it := range f.Items {
		if strings.TrimSpace(it.ProjectID) == strings.TrimSpace(projectID) {
			bag = append(bag, it)
		}
	}
	return buildCompanyWeeklyStatBoxes(bag)
}

// ProjectIDs 항목이 있는 사업 ID(미연결 제외). 가장 이른 날짜 순.
func (f WeeklyFacts) ProjectIDs() []string {
	first := map[string]string{}
	for _, it := range f.Items {
		id := strings.TrimSpace(it.ProjectID)
		if id == "" {
			continue
		}
		if d, ok := first[id]; !ok || it.Date < d {
			first[id] = it.Date
		}
	}
	out := make([]string, 0, len(first))
	for id := range first {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool {
		if first[out[i]] != first[out[j]] {
			return first[out[i]] < first[out[j]]
		}
		return out[i] < out[j]
	})
	return out
}

// KindTotals 전체 항목을 종류별로 센다(미연결 포함).
func (f WeeklyFacts) KindTotals() map[string]int {
	out := map[string]int{}
	for _, it := range f.Items {
		out[it.BoxKey]++
	}
	return out
}

// UnlinkedCount 사업이 연결되지 않은 항목 수.
func (f WeeklyFacts) UnlinkedCount() int {
	n := 0
	for _, it := range f.Items {
		if strings.TrimSpace(it.ProjectID) == "" {
			n++
		}
	}
	return n
}

// ReportProjectIDs 보고서에 사업 행이 있는 사업 ID(업무 회의의 「보고서 미포함」 표시용).
func (r *StatsRepo) ReportProjectIDs(orgID string) (map[string]bool, error) {
	rows, err := r.ListWeeklyReportRowsOrg(orgID, true)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, row := range rows {
		if id := strings.TrimSpace(row.ProjectID); id != "" {
			out[id] = true
		}
	}
	return out, nil
}
