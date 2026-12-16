package repository

import (
	"sort"
	"strings"

	"customer-support/internal/model"
)

// 95-270 5-1: 보고서 행이 없어도 해당 조직의 실적·계획 업무가 있으면 가상 행을 자동으로 만든다(virtualActivityRows 95-197 와 같은 방식).
//   - 행 없는 사업(같은 조직 사업이든 타 조직 사업이든, 업무는 이 조직 것): 사업별 가상 행 PRJ-<조직>-<사업ID>
//   - 사업 없는 업무: 「기타 업무(사업 미연결)」 가상 행 ACT-unlinked-<조직>
//
// 키에 조직을 넣는 것은 weekly_report_rows.row_key 가 전역 PK 라서 타 조직 사업을 두 조직이 각자 행으로 둘 때 충돌하지 않게 하기 위해서다.

const (
	virtualProjectRowPrefix = "PRJ-"
	virtualUnlinkedKeyBase  = "ACT-unlinked-"
	virtualProjectSortBase  = 20000
)

func virtualProjectRowKey(orgID, projectID string) string {
	return virtualProjectRowPrefix + strings.TrimSpace(orgID) + "-" + strings.TrimSpace(projectID)
}

func virtualUnlinkedRowKey(orgID string) string { return virtualUnlinkedKeyBase + strings.TrimSpace(orgID) }

// IsVirtualWeeklyRowKey 자동 생성 가상 행 키인지.
func IsVirtualWeeklyRowKey(key string) bool {
	return strings.HasPrefix(key, virtualProjectRowPrefix) || strings.HasPrefix(key, virtualUnlinkedKeyBase)
}

// autoVirtualRows 첫 미배정 목록에서 가상 행을 만든다. allRows 는 비활성 포함 등록 행(비활성으로 둔 행은 되살리지 않는다).
func autoVirtualRows(orgID string, allRows []weeklyReportRow, unassigned []model.CompanyWeeklyUnassigned) (projRows []weeklyReportRow, unlinked *weeklyReportRow) {
	if orgID == OrgAll || strings.TrimSpace(orgID) == "" {
		return nil, nil
	}
	have := map[string]bool{}
	hasUnlinked := false
	for _, row := range allRows {
		if pid := strings.TrimSpace(row.ProjectID); pid != "" {
			have[pid] = true
		}
		if activityKindOf(row) == "unlinked" {
			hasUnlinked = true
		}
	}
	names := map[string]string{}
	var order []string
	noProject := false
	for _, u := range unassigned {
		if u.MatchPending || u.Reason == model.UnassignedReasonMatchPending {
			continue
		}
		pid := strings.TrimSpace(u.ProjectID)
		if pid == "" {
			// 사업 없는 「업무」가 있을 때만 기타 업무 행을 만든다. AS·정기점검만 사업이 없는 경우는 종전처럼 미포함(사업 연결 링크)에 둔다.
			if u.Reason == model.UnassignedReasonNoProject && u.Kind == model.ScopeWorkAdmin {
				noProject = true
			}
			continue
		}
		if have[pid] {
			continue
		}
		if _, ok := names[pid]; !ok {
			names[pid] = firstNonEmpty(strings.TrimSpace(u.ProjectName), pid)
			order = append(order, pid)
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return names[order[i]] < names[order[j]] })
	for i, pid := range order {
		projRows = append(projRows, weeklyReportRow{
			Key: virtualProjectRowKey(orgID, pid), DisplayName: names[pid], Kind: "project", ProjectID: pid,
			OrgID: orgID, SortOrder: virtualProjectSortBase + i, Active: true,
		})
	}
	if noProject && !hasUnlinked {
		unlinked = &weeklyReportRow{
			Key: virtualUnlinkedRowKey(orgID), DisplayName: "기타 업무(사업 미연결)", Kind: "activity", ActivityKind: "unlinked",
			OrgID: orgID, SortOrder: virtualProjectSortBase + 5000, Active: true,
		}
	}
	return projRows, unlinked
}

// insertVirtualProjectRows 활동 가상 행(ACT-…) 앞에 사업 가상 행을 끼운다.
func insertVirtualProjectRows(rows, add []weeklyReportRow) []weeklyReportRow {
	if len(add) == 0 {
		return rows
	}
	at := len(rows)
	for i, row := range rows {
		if strings.HasPrefix(row.Key, "ACT-") {
			at = i
			break
		}
	}
	out := make([]weeklyReportRow, 0, len(rows)+len(add))
	out = append(out, rows[:at]...)
	out = append(out, add...)
	out = append(out, rows[at:]...)
	return out
}

// MaterializeVirtualWeeklyRows 95-270: 확정 시 가상 행(사업·기타 업무)을 실제 행으로 저장한다. 키를 그대로 쓰므로
// 저장본(줄·숨김)이 이어지고, 이미 있으면 건너뛰어 멱등이다. 만든 행 수를 돌려준다.
func (r *StatsRepo) MaterializeVirtualWeeklyRows(orgID string, draft model.CompanyWeeklyDraft) (int, error) {
	orgID, err := RequireInsertOrg(orgID)
	if err != nil {
		return 0, err
	}
	all, err := r.ListWeeklyReportRowsOrg(orgID, false)
	if err != nil {
		return 0, err
	}
	haveKey := map[string]bool{}
	haveProject := map[string]bool{}
	haveUnlinked := false
	for _, row := range all {
		haveKey[row.Key] = true
		if pid := strings.TrimSpace(row.ProjectID); pid != "" {
			haveProject[pid] = true
		}
		if activityKindOf(row) == "unlinked" {
			haveUnlinked = true
		}
	}
	n := 0
	for _, row := range draft.Rows {
		if !IsVirtualWeeklyRowKey(row.RowKey) || haveKey[row.RowKey] {
			continue
		}
		no, sortN := nextWeeklyNoAndSort(all)
		in := WeeklyReportRowInput{Key: row.RowKey, OrgID: orgID, DisplayName: row.DisplayName, Kind: row.RowKind,
			ActivityKind: row.ActivityKind, ProjectID: row.ProjectID, NoLabel: no, SortOrder: sortN, Active: true}
		if row.RowKind == "project" {
			if haveProject[strings.TrimSpace(row.ProjectID)] {
				continue
			}
			haveProject[strings.TrimSpace(row.ProjectID)] = true
		} else if row.ActivityKind == "unlinked" {
			if haveUnlinked {
				continue
			}
			haveUnlinked = true
		} else {
			continue
		}
		if _, err := r.InsertWeeklyReportRow(in); err != nil {
			return n, err
		}
		haveKey[row.RowKey] = true
		all = append(all, weeklyReportRow{Key: row.RowKey, NoLabel: no, SortOrder: sortN, SheetRow: 20 + sortN})
		n++
	}
	return n, nil
}
