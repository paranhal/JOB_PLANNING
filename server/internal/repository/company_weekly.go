package repository

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"customer-support/internal/appclock"
	"customer-support/internal/model"
)

const mntDoneDateSQL = `COALESCE(NULLIF(TRIM(v.completed_date),''), v.visit_date)`

// CompanyWeeklyPeriod 기준일(월요일) → 전주·금주·시트 이름 기본값. §16.6.3
func CompanyWeeklyPeriod(anchor time.Time) model.CompanyWeeklyPeriod {
	return ReportPeriodFor(anchor, appclock.Now())
}

var weekdayKo = []string{"일", "월", "화", "수", "목", "금", "토"}

// ReportPeriodFor 95-227: 회의일(월요일) → 실적 기간(전주 월~일)을 한 곳에서 만든다.
// 실적 종료일 = min(전주 일요일, now). 시작일이 now 보다 미래면 Future(집계 없음).
func ReportPeriodFor(anchor, now time.Time) model.CompanyWeeklyPeriod {
	loc := anchor.Location()
	y, m, d := anchor.Date()
	day := time.Date(y, m, d, 0, 0, 0, 0, loc)
	wd := int(day.Weekday())
	if wd == 0 {
		wd = 7
	}
	thisMon := day.AddDate(0, 0, -(wd - 1))
	prevMon := thisMon.AddDate(0, 0, -7)
	prevSun := prevMon.AddDate(0, 0, 6)
	thisSun := thisMon.AddDate(0, 0, 6)
	weekN := nthMondayOfMonth(prevMon)
	year := prevMon.Year()
	month := int(prevMon.Month())
	today := time.Date(now.In(loc).Year(), now.In(loc).Month(), now.In(loc).Day(), 0, 0, 0, 0, loc)
	prevToEx := thisMon
	effTo := prevSun
	clipped, future := false, false
	switch {
	case today.Before(prevMon):
		future = true
		prevToEx = prevMon
		effTo = prevMon.AddDate(0, 0, -1)
	case today.Before(prevSun):
		clipped = true
		prevToEx = today.AddDate(0, 0, 1)
		effTo = today
	}
	header := fmt.Sprintf("실적 %s · 회의일 %d/%d", companyWeekRangeLabel(prevMon, prevSun), int(thisMon.Month()), thisMon.Day())
	switch {
	case future:
		header = fmt.Sprintf("실적 %s · 아직 시작 전(집계할 데이터 없음) · 회의일 %d/%d", companyWeekRangeLabel(prevMon, prevSun), int(thisMon.Month()), thisMon.Day())
	case clipped:
		header = fmt.Sprintf("실적 %d.%d(월)~%d.%d(%s) · 집계 중(오늘까지) · 회의일 %d/%d",
			int(prevMon.Month()), prevMon.Day(), int(effTo.Month()), effTo.Day(), weekdayKo[effTo.Weekday()], int(thisMon.Month()), thisMon.Day())
	}
	wiA, wiM := WeekInfoOf(prevMon), WeekInfoOf(thisMon)
	return model.CompanyWeeklyPeriod{
		Clipped: clipped, Future: future, EffectiveTo: effTo.Format("2006-01-02"),
		WeekLabelActual:  fmt.Sprintf("%d월 %d주차", wiA.Month, wiA.WeekN),
		WeekLabelMeeting: fmt.Sprintf("%d월 %d주차", wiM.Month, wiM.WeekN),
		HeaderLabel:      header,
		Anchor:           thisMon.Format("2006-01-02"),
		PrevFrom:         prevMon.Format("2006-01-02"),
		PrevTo:           prevSun.Format("2006-01-02"),
		PrevToEx:         prevToEx.Format("2006-01-02"),
		ThisFrom:         thisMon.Format("2006-01-02"),
		ThisTo:           thisSun.Format("2006-01-02"),
		ThisToEx:         thisMon.AddDate(0, 0, 7).Format("2006-01-02"),
		SheetNameDefault: fmt.Sprintf("%d.%d월%d주(업무)", year%100, month, weekN),
		TitleE1:          fmt.Sprintf("'%d년 %d월 %d주차 주간업무보고", year%100, month, weekN),
		PrevRangeLabel:   companyWeekRangeLabel(prevMon, prevSun),
		ThisRangeLabel:   companyWeekRangeLabel(thisMon, thisSun),
		Year:             year,
		Month:            month,
		WeekN:            weekN,
	}
}

func companyWeekRangeLabel(mon, sun time.Time) string {
	return fmt.Sprintf("%d.%d(월)~%d.%d(일)", int(mon.Month()), mon.Day(), int(sun.Month()), sun.Day())
}

// WeekInfoOf 그 주 월요일 기준 목요일 달·주차. 화면·새 엑셀이 이 함수만 쓴다.
func WeekInfoOf(monday time.Time) model.WeekInfo {
	loc := monday.Location()
	y, m, d := monday.Date()
	mon := time.Date(y, m, d, 0, 0, 0, 0, loc)
	wd := int(mon.Weekday())
	if wd == 0 {
		wd = 7
	}
	mon = mon.AddDate(0, 0, -(wd - 1))
	thu := mon.AddDate(0, 0, 3)
	n := (thu.Day() + 6) / 7
	return model.WeekInfo{
		Monday: mon,
		Sunday: mon.AddDate(0, 0, 6),
		Year:   thu.Year(),
		Month:  int(thu.Month()),
		WeekN:  n,
	}
}

// WeeklyPlanBounds 보고 주 W(월요일) 기준 이월·차주 계획 구간.
type WeeklyPlanBounds struct {
	WeekFrom string // W 월요일
	WeekToEx string // W+7
	PlanFrom string // W+7 (차주)
	PlanToEx string // W+14
}

func WeeklyPlanWindow(contentMonday time.Time) WeeklyPlanBounds {
	// 이월·차주 계획 구간은 오늘로 자르지 않는다(전체 주 기준).
	anchor := contentMonday.AddDate(0, 0, 7)
	p := ReportPeriodFor(anchor, anchor.AddDate(0, 1, 0))
	return WeeklyPlanBounds{
		WeekFrom: p.PrevFrom, WeekToEx: p.PrevToEx,
		PlanFrom: p.ThisFrom, PlanToEx: p.ThisToEx,
	}
}

func nthMondayOfMonth(mon time.Time) int {
	n := 0
	for d := 1; d <= mon.Day(); d++ {
		t := time.Date(mon.Year(), mon.Month(), d, 0, 0, 0, 0, mon.Location())
		if t.Weekday() == time.Monday {
			n++
		}
	}
	return n
}

// BuildCompanyWeeklyDraft 전사 주간업무보고 20~25행 F·G 초안. §16.6.5~7
func (r *StatsRepo) BuildCompanyWeeklyDraft(anchor time.Time) (model.CompanyWeeklyDraft, error) {
	return r.BuildCompanyWeeklyDraftOrg(anchor, OrgAll)
}

func (r *StatsRepo) BuildCompanyWeeklyDraftOrg(anchor time.Time, orgID string) (model.CompanyWeeklyDraft, error) {
	return r.buildCompanyWeeklyDraftOrg(anchor, orgID, true)
}

// BuildCompanyWeeklyDraftOrgManual 95-270 이전 동작(가상 행 자동 생성 없음). 미포함 판정 층의 점검·진단용.
func (r *StatsRepo) BuildCompanyWeeklyDraftOrgManual(anchor time.Time, orgID string) (model.CompanyWeeklyDraft, error) {
	return r.buildCompanyWeeklyDraftOrg(anchor, orgID, false)
}

// buildCompanyWeeklyDraftOrg autoVirtual=false 는 95-270 이전 동작(행 없는 사업·사업 없는 업무를 미포함 구역에만 둔다).
// 미포함 판정 층(listCompanyUnassigned)을 따로 시험할 때만 쓴다.
func (r *StatsRepo) buildCompanyWeeklyDraftOrg(anchor time.Time, orgID string, autoVirtual bool) (model.CompanyWeeklyDraft, error) {
	orgID, err := reportOrgID(orgID)
	if err != nil {
		return model.CompanyWeeklyDraft{}, err
	}
	p := CompanyWeeklyPeriod(anchor)
	mapRows, err := r.ListWeeklyReportRowsOrg(orgID, true)
	if err != nil {
		return model.CompanyWeeklyDraft{}, err
	}
	mapped := map[string]bool{}
	for _, row := range mapRows {
		if id := strings.TrimSpace(row.ProjectID); id != "" {
			mapped[id] = true
		}
	}

	registeredRows := len(mapRows)

	win := WeeklyPlanWindow(mustParseDay(p.PrevFrom, anchor.Location()))
	// 95-227: 실적(완료·미완) 구간은 오늘로 잘린 값을 쓴다. 계획 구간(PlanFrom~PlanToEx)은 자르지 않는다.
	win.WeekToEx = p.PrevToEx
	incomplete, err := r.listIncompleteMntVisits(win.WeekFrom, win.WeekToEx, orgID)
	if err != nil {
		return model.CompanyWeeklyDraft{}, err
	}

	if vrows, e := r.virtualActivityRows(mapRows, p, orgID); e != nil {
		return model.CompanyWeeklyDraft{}, e
	} else {
		mapRows = append(mapRows, vrows...)
	}

	unassigned, err := r.listCompanyUnassigned(p, mapped, orgID)
	if err != nil {
		return model.CompanyWeeklyDraft{}, err
	}
	// 95-270 5-1: 행이 없는 사업·사업 없는 업무는 가상 행으로 자동 반영한다(저장 전에도 보고서에 보이고, 확정 시 실제 행이 된다).
	if allRows, e := r.ListWeeklyReportRowsOrg(orgID, false); e == nil && autoVirtual {
		vproj, vunl := autoVirtualRows(orgID, allRows, unassigned)
		if len(vproj) > 0 {
			for _, vr := range vproj {
				mapped[strings.TrimSpace(vr.ProjectID)] = true
			}
			mapRows = insertVirtualProjectRows(mapRows, vproj)
			if unassigned, err = r.listCompanyUnassigned(p, mapped, orgID); err != nil {
				return model.CompanyWeeklyDraft{}, err
			}
		}
		if vunl != nil {
			mapRows = append(mapRows, *vunl)
		}
	}
	if hasMntAsActivity(mapRows) {
		unassigned = dropUnassignedKindsForActivity(unassigned, orgID)
	}

	out := model.CompanyWeeklyDraft{Period: p, IncompleteMnt: incomplete}
	if registeredRows == 0 && orgID != OrgAll {
		out.NoRegisteredRows = true
		if add, e := r.listAddableOrgProjects(orgID); e == nil {
			out.AddableProjects = add
		}
	}
	for i, row := range mapRows {
		item := model.CompanyWeeklyRow{
			RowKey:       row.Key,
			SheetRow:     20 + i,
			Division:     row.Division,
			Team:         row.Team,
			NoLabel:      row.NoLabel,
			DisplayName:  row.DisplayName,
			ProjectID:    row.ProjectID,
			RowKind:      row.Kind,
			ActivityKind: row.ActivityKind,
			Highlight:    row.Highlight,
			IsActive:     row.Active,
		}
		if row.Kind == "project" && strings.TrimSpace(row.ProjectID) == "" {
			item.MissingProject = true
		}
		if row.Kind == "activity" {
			item.PrevText, item.PlanText, item.AutoDone, item.AutoPlan, err = r.composeActivityTexts(row, p, mapped, orgID, unassigned)
			if err != nil {
				return out, err
			}
		} else if pid := strings.TrimSpace(row.ProjectID); pid != "" {
			item.MntDoneSites, err = r.countCompanyMntSitesDone(pid, win.WeekFrom, win.WeekToEx, orgID)
			if err != nil {
				return out, err
			}
			item.ASDoneCount, err = r.countCompanyASDone(pid, win.WeekFrom, win.WeekToEx, orgID)
			if err != nil {
				return out, err
			}
			item.MntPlanSites, err = r.countCompanyMntSitesPlanned(pid, win.PlanFrom, win.PlanToEx, orgID)
			if err != nil {
				return out, err
			}
			doneNames, doneCust, err := r.listCompanyMntSiteNames(pid, win.WeekFrom, win.WeekToEx, orgID, false)
			if err != nil {
				return out, err
			}
			planNames, planCust, err := r.listCompanyMntSiteNames(pid, win.PlanFrom, win.PlanToEx, orgID, true)
			if err != nil {
				return out, err
			}
			adminDone, err := r.listCompanyAdminDone(pid, win.WeekFrom, win.WeekToEx, orgID)
			if err != nil {
				return out, err
			}
			adminPlan, err := r.listCompanyAdminPlanOpen(pid, win.PlanFrom, win.PlanToEx, orgID)
			if err != nil {
				return out, err
			}
			st, err := r.listCompanyAdminWeekStatus(pid, win.WeekFrom, win.WeekToEx, win.PlanFrom, win.PlanToEx, orgID)
			if err != nil {
				return out, err
			}
			asFollow, err := r.listCompanyASNextActionPlan(pid, win.PlanFrom, win.PlanToEx, orgID)
			if err != nil {
				return out, err
			}
			adminPlan = append(adminPlan, asFollow...)
			carry, err := r.listCompanyAdminCarry(pid, win.WeekFrom, win.PlanFrom, orgID)
			if err != nil {
				return out, err
			}
			openAS, err := r.listCompanyASOpen(pid, orgID, p)
			if err != nil {
				return out, err
			}
			carry = dropHasPlan(carry, st.HasPlan) // 95-213: 차주 업무 계획이 있으면 이월 줄을 만들지 않는다
			mntCarry := incompleteMntCarry(incomplete, pid)
			mntCust := mergeCustSet(doneCust, planCust)
			item.PrevText, item.AutoDone = composePrevBundleProg(item.MntDoneSites, doneNames, item.ASDoneCount, openAS, dropDupMntAdmin(adminDone, doneCust), dropDupMntAdmin(st.Prog, doneCust), pid)
			item.PlanText, item.AutoPlan = composePlanBundleX(item.MntPlanSites, planNames, dropDupMntAdmin(adminPlan, mntCust), dropDupMntAdmin(carry, mntCust), mntCarry, st.PlanExtra, pid)
		}
		out.Rows = append(out.Rows, item)
	}

	if hasUnlinkedActivity(mapRows) {
		unassigned = dropUnassignedByReason(unassigned, model.UnassignedReasonNoProject)
	}
	out.Unassigned = unassigned
	out.UnassignedNoRow, out.UnassignedForeign, out.UnassignedNoProject, out.UnassignedMatchPending = SplitCompanyUnassigned(unassigned, orgID)
	for _, g := range out.UnassignedNoRow {
		out.UnassignedNoRowTaskN += g.Count
	}
	for _, g := range out.UnassignedForeign {
		out.UnassignedForeignTaskN += g.Count
	}
	out.UnassignedMainN = out.UnassignedNoRowTaskN + len(out.UnassignedNoProject) + len(out.UnassignedMatchPending)
	return out, nil
}

func companyWeeklyRowFilter(orgID string, basis model.DateBasis) model.StatsMeetingFilter {
	return model.StatsMeetingFilter{OrgID: orgID, DateBasis: basis, SkipProjectKind: true}
}

func companyWeeklyAdminFilter(orgID string, basis model.DateBasis) model.StatsMeetingFilter {
	return model.StatsMeetingFilter{OrgID: orgID, DateBasis: basis, SkipProjectKind: true, ExcludeSalesActivity: true}
}

func companyWeeklyProjectTestSQL(projectIDExpr string) string {
	return ` AND (
		TRIM(COALESCE(` + projectIDExpr + `,'')) = ''
		OR NOT EXISTS (
			SELECT 1 FROM work_projects _pt
			WHERE _pt.project_id = ` + projectIDExpr + `
			  AND COALESCE(_pt.is_test,0)=1
		)
	)`
}

func companyWeeklyMntActorSQL(orgID string) (string, []interface{}) {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" || orgID == OrgAll {
		return "", nil
	}
	return ` AND (
		EXISTS (
			SELECT 1 FROM maintenance_plans mp
			WHERE mp.plan_id = v.plan_id AND TRIM(COALESCE(mp.org_id,'')) = ?
		)
		OR EXISTS (
			SELECT 1 FROM users u
			WHERE TRIM(COALESCE(u.org_id,'')) = ?
			  AND (
			        (TRIM(COALESCE(v.assignee_user_id,'')) != '' AND u.user_id = v.assignee_user_id)
			     OR (TRIM(COALESCE(v.assignee,'')) != '' AND TRIM(u.full_name) = TRIM(v.assignee))
			  )
		)
	)`, []interface{}{orgID, orgID}
}

func SplitCompanyUnassigned(in []model.CompanyWeeklyUnassigned, viewOrg string) (groups, foreign []model.CompanyWeeklyUnassignedProject, noProject, matchPending []model.CompanyWeeklyUnassigned) {
	viewOrg = strings.TrimSpace(viewOrg)
	order := make([]string, 0)
	by := map[string]*model.CompanyWeeklyUnassignedProject{}
	ford := make([]string, 0)
	fby := map[string]*model.CompanyWeeklyUnassignedProject{}
	for _, u := range in {
		if u.MatchPending || u.Reason == model.UnassignedReasonMatchPending {
			matchPending = append(matchPending, u)
			continue
		}
		if strings.TrimSpace(u.ProjectID) == "" {
			noProject = append(noProject, u)
			continue
		}
		porg := strings.TrimSpace(u.ProjectOrgID)
		isForeign := viewOrg != "" && viewOrg != OrgAll && porg != "" && porg != viewOrg
		if isForeign {
			u.Reason = model.UnassignedReasonForeign
			g, ok := fby[u.ProjectID]
			if !ok {
				g = &model.CompanyWeeklyUnassignedProject{
					ProjectID: u.ProjectID, ProjectName: u.ProjectName,
					ProjectOrgID: porg, ProjectKind: u.ProjectKind,
				}
				fby[u.ProjectID] = g
				ford = append(ford, u.ProjectID)
			}
			g.Items = append(g.Items, u)
			g.Count++
			continue
		}
		g, ok := by[u.ProjectID]
		if !ok {
			g = &model.CompanyWeeklyUnassignedProject{
				ProjectID: u.ProjectID, ProjectName: u.ProjectName,
				ProjectOrgID: porg, ProjectKind: u.ProjectKind,
			}
			by[u.ProjectID] = g
			order = append(order, u.ProjectID)
		}
		g.Items = append(g.Items, u)
		g.Count++
	}
	for _, id := range order {
		g := by[id]
		g.KindSummary = unassignedKindSummary(g.Items)
		groups = append(groups, *g)
	}
	for _, id := range ford {
		g := fby[id]
		g.KindSummary = unassignedKindSummary(g.Items)
		foreign = append(foreign, *g)
	}
	return groups, foreign, noProject, matchPending
}

func unassignedKindSummary(items []model.CompanyWeeklyUnassigned) string {
	counts := map[string]int{}
	var labels []string
	seen := map[string]bool{}
	for _, it := range items {
		lab := strings.TrimSpace(it.KindLabel)
		if lab == "" {
			lab = it.Kind
		}
		counts[lab]++
		if !seen[lab] {
			seen[lab] = true
			labels = append(labels, lab)
		}
	}
	var parts []string
	for _, lab := range labels {
		parts = append(parts, fmt.Sprintf("%s %d", lab, counts[lab]))
	}
	return strings.Join(parts, " · ")
}

func mustParseDay(iso string, loc *time.Location) time.Time {
	t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(iso), loc)
	if err != nil {
		return time.Now().In(loc)
	}
	return t
}

func incompleteMntCarry(visits []model.IncompleteMntVisit, projectID string) []adminLine {
	var out []adminLine
	for _, v := range visits {
		if strings.TrimSpace(v.ProjectID) != projectID {
			continue
		}
		title := strings.TrimSpace(v.OrgName)
		if title == "" {
			title = v.VisitID
		}
		out = append(out, adminLine{ID: v.VisitID, Title: "정기점검 " + title, Date: v.VisitDate, ProjectID: projectID, CustomerID: "", WorkType: "mnt"})
	}
	return out
}

func hasMntAsActivity(rows []weeklyReportRow) bool {
	for _, row := range rows {
		if row.Kind == "activity" && row.ActivityKind == "mnt_as" {
			return true
		}
	}
	return false
}

func dropUnassignedKinds(in []model.CompanyWeeklyUnassigned, kinds ...string) []model.CompanyWeeklyUnassigned {
	skip := map[string]bool{}
	for _, k := range kinds {
		skip[k] = true
	}
	var out []model.CompanyWeeklyUnassigned
	for _, row := range in {
		if skip[row.Kind] {
			continue
		}
		out = append(out, row)
	}
	return out
}

// dropUnassignedKindsForActivity mnt_as 행이 있을 때 같은 조직 미매핑 AS·점검은 그 행 집계와 겹치므로 뺀다.
// 사업 없음·다른 조직 사업은 미포함 목록에 남긴다(95-34).
func dropUnassignedKindsForActivity(in []model.CompanyWeeklyUnassigned, orgID string) []model.CompanyWeeklyUnassigned {
	orgID = strings.TrimSpace(orgID)
	var out []model.CompanyWeeklyUnassigned
	for _, row := range in {
		k := row.Kind
		if k != model.ScopeWorkMaintenance && k != model.ScopeWorkAS {
			out = append(out, row)
			continue
		}
		if strings.TrimSpace(row.ProjectID) == "" {
			out = append(out, row)
			continue
		}
		porg := strings.TrimSpace(row.ProjectOrgID)
		if orgID != "" && orgID != OrgAll && porg != "" && porg != orgID {
			out = append(out, row)
			continue
		}
	}
	return out
}

func composePrevText(mntSites int, names []string, asCount int, admin []adminLine) string {
	text, _ := composePrevBundle(mntSites, names, asCount, asOpenSummary{}, admin, "")
	return text
}

func composePlanText(mntSites int, names []string, plan, carry []adminLine) string {
	text, _ := composePlanBundle(mntSites, names, plan, carry, nil, "")
	return text
}

func composePrevBundle(mntSites int, names []string, asCount int, open asOpenSummary, admin []adminLine, projectID string) (string, []model.CompanyWeeklyAutoLine) {
	return composePrevBundleProg(mntSites, names, asCount, open, admin, nil, projectID)
}

// composePrevBundleProg 95-212: 완료 줄 뒤에 「진행 중」 줄을 붙인다(완료와 진행은 합치지 않는다).
func composePrevBundleProg(mntSites int, names []string, asCount int, open asOpenSummary, admin, progress []adminLine, projectID string) (string, []model.CompanyWeeklyAutoLine) {
	var auto []model.CompanyWeeklyAutoLine
	core := formatMntSitesCore(mntSites, names)
	if core != "" && asCount > 0 {
		auto = append(auto, model.CompanyWeeklyAutoLine{Key: "agg:done:" + projectID, Text: core + fmt.Sprintf(", AS %d건 처리완료", asCount)})
	} else if core != "" {
		auto = append(auto, model.CompanyWeeklyAutoLine{Key: "agg:done:" + projectID, Text: core})
	} else if asCount > 0 {
		auto = append(auto, model.CompanyWeeklyAutoLine{Key: "agg:done:" + projectID, Text: fmt.Sprintf("AS %d건 처리완료", asCount)})
	}
	if open.N > 0 {
		auto = append(auto, model.CompanyWeeklyAutoLine{Key: "as:open:" + projectID, Text: formatASOpenLine(open)})
	}
	for _, a := range groupWeeklyAdminLines(weeklySecDone, admin) {
		text := a.Title
		if isTaskAdminLine(a) {
			text = weeklyDatedTitle(a)
		} else if strings.TrimSpace(a.Date) != "" {
			text = a.Title + "(" + slashMD(a.Date) + ")"
		}
		auto = append(auto, model.CompanyWeeklyAutoLine{Key: weeklyLineKey("task", a), Text: text})
	}
	var noAction []adminLine
	for _, a := range progress {
		if a.Action != "" { // 조치 요지가 있는 줄은 업무별 1줄
			auto = append(auto, model.CompanyWeeklyAutoLine{Key: lineKey("prog", a.ID), Text: weeklyStatusText(a)})
		} else {
			noAction = append(noAction, a)
		}
	}
	for _, a := range groupWeeklyAdminLines(weeklySecProg, noAction) {
		auto = append(auto, model.CompanyWeeklyAutoLine{Key: weeklyLineKey("prog", a), Text: weeklyProgressTitle(a)})
	}
	auto = dedupeAutoLines(auto)
	return joinAutoLines(auto), auto
}

// weeklyLineKey 묶음 줄은 grp: Key, 낱줄은 종류:ID.
func weeklyLineKey(kind string, a adminLine) string {
	if k := strings.TrimSpace(a.GroupKey); k != "" {
		return k
	}
	return lineKey(kind, a.ID)
}

func composePlanBundle(mntSites int, names []string, plan, carry, mntCarry []adminLine, projectID string) (string, []model.CompanyWeeklyAutoLine) {
	return composePlanBundleX(mntSites, names, plan, carry, mntCarry, nil, projectID)
}

// composePlanBundleX 95-213: 계획 줄 뒤에 세부 조치 항목 계획 줄(extra)을 붙인다.
func composePlanBundleX(mntSites int, names []string, plan, carry, mntCarry []adminLine, extra []model.CompanyWeeklyAutoLine, projectID string) (string, []model.CompanyWeeklyAutoLine) {
	var auto []model.CompanyWeeklyAutoLine
	if core := formatMntSitesCore(mntSites, names); core != "" {
		auto = append(auto, model.CompanyWeeklyAutoLine{Key: "agg:plan:" + projectID, Text: core})
	}
	for _, a := range groupWeeklyAdminLines(weeklySecPlan, plan) {
		kind, text := "task", a.Title
		if a.WorkType == "as" {
			kind = "as"
		} else if isTaskAdminLine(a) {
			text = weeklyDatedTitle(a)
		}
		auto = append(auto, model.CompanyWeeklyAutoLine{Key: weeklyLineKey(kind, a), Text: text})
	}
	auto = append(auto, extra...)
	for _, a := range groupWeeklyAdminLines(weeklySecCarry, carry) {
		auto = append(auto, model.CompanyWeeklyAutoLine{Key: weeklyLineKey("task", a), Text: weeklyCarryTitle(a)})
	}
	for _, a := range mntCarry {
		auto = append(auto, model.CompanyWeeklyAutoLine{Key: lineKey("mnt", a.ID), Text: carryTitle(a.Title)})
	}
	auto = dedupeAutoLines(auto)
	return joinAutoLines(auto), auto
}

func joinAutoLines(auto []model.CompanyWeeklyAutoLine) string {
	var lines []string
	for _, a := range auto {
		t := strings.TrimSpace(a.Text)
		if t == "" {
			continue
		}
		if !strings.HasPrefix(t, "·") {
			t = "·" + t
		}
		lines = append(lines, t)
	}
	return strings.Join(lines, "\n")
}

func carryTitle(title string) string {
	title = strings.TrimSpace(title)
	if strings.Contains(title, "이월") || strings.Contains(title, "지연") {
		return title
	}
	return title + "(이월)"
}

func lineKey(kind, id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		id = "_"
	}
	return kind + ":" + id
}

func formatASOpenLine(open asOpenSummary) string {
	core := fmt.Sprintf("AS 진행 %d건", open.N)
	if strings.TrimSpace(open.Detail) == "" {
		return core
	}
	return core + "(" + open.Detail + ")"
}

func formatMntSitesCore(n int, names []string) string {
	if n <= 0 {
		return ""
	}
	names = uniqSortedNames(names)
	core := fmt.Sprintf("정기점검 %d사이트", n)
	if len(names) == 0 {
		return core
	}
	shown := names
	extra := 0
	if len(shown) > 5 {
		extra = len(shown) - 5
		shown = shown[:5]
	}
	core += "(" + strings.Join(shown, "·")
	if extra > 0 {
		core += fmt.Sprintf(" 외 %d곳", extra)
	}
	core += ")"
	return core
}

func uniqSortedNames(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func dropDupMntAdmin(lines []adminLine, mntCust map[string]bool) []adminLine {
	if len(mntCust) == 0 {
		return lines
	}
	var out []adminLine
	for _, a := range lines {
		if strings.Contains(a.Title, "정기점검") && mntCust[strings.TrimSpace(a.CustomerID)] {
			continue
		}
		out = append(out, a)
	}
	return out
}

func mergeCustSet(a, b map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k, v := range a {
		if v {
			out[k] = true
		}
	}
	for k, v := range b {
		if v {
			out[k] = true
		}
	}
	return out
}

func slashMD(iso string) string {
	t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(iso), time.Local)
	if err != nil {
		return iso
	}
	return fmt.Sprintf("%d/%d", int(t.Month()), t.Day())
}

type adminLine struct {
	ID, Title, Date, ProjectID, ParentID, Role, CustomerID, WorkType string
	ParentTitle                                                      string   // 95-205: 상위 업무 제목(묶음 대표 제목)
	GroupKey                                                         string   // 95-205: 묶음 줄 Key(grp:구역:묶음ID). 비면 낱줄 Key
	Dates                                                            []string // 95-205: 묶음에 든 건의 날짜
	Count                                                            int      // 95-205: 묶음에 든 건 수
	DelayN                                                           int      // 95-205: 이월 지연 주 수
	Status, Action                                                   string   // 95-213: 업무 상태, 실적 주 조치 요지
}

type asOpenSummary struct {
	N      int
	Detail string
}

const companyWeeklyAdminTypesSQL = `t.work_type IN ('admin','support','project_work','work','sales')`

func companyWeeklyTaskKindLabel(wtype string) string {
	switch wtype {
	case model.WBWorkProjectWork:
		return "작업"
	case model.WBWorkSales:
		return "영업"
	default:
		return "행정/지원"
	}
}

func hasUnlinkedActivity(rows []weeklyReportRow) bool {
	for _, row := range rows {
		if activityKindOf(row) == "unlinked" {
			return true
		}
	}
	return false
}

func dropUnassignedByReason(in []model.CompanyWeeklyUnassigned, reason string) []model.CompanyWeeklyUnassigned {
	var out []model.CompanyWeeklyUnassigned
	for _, row := range in {
		if row.Reason == reason {
			continue
		}
		out = append(out, row)
	}
	return out
}

func (r *StatsRepo) countCompanyMntSitesDone(projectID, from, toEx, orgID string) (int, error) {
	mntSQL, mntArgs := r.filterMnt(companyWeeklyRowFilter(orgID, model.BasisComplete))
	var n int
	args := append([]interface{}{from, toEx, projectID}, mntArgs...)
	err := r.db.QueryRow(`
		SELECT COUNT(DISTINCT v.customer_id) FROM maintenance_visits v
		WHERE COALESCE(v.completed,0)=1
		  AND `+mntDoneDateSQL+` >= ? AND `+mntDoneDateSQL+` < ?
		  AND TRIM(COALESCE(v.project_id,'')) = ?`+mntSQL, args...).Scan(&n)
	return n, err
}

func (r *StatsRepo) countCompanyMntSitesPlanned(projectID, from, toEx, orgID string) (int, error) {
	mntSQL, mntArgs := r.filterMnt(companyWeeklyRowFilter(orgID, model.BasisVisit))
	var n int
	args := append([]interface{}{from, toEx, projectID}, mntArgs...)
	err := r.db.QueryRow(`
		SELECT COUNT(DISTINCT v.customer_id) FROM maintenance_visits v
		WHERE v.visit_date >= ? AND v.visit_date < ?
		  AND TRIM(COALESCE(v.project_id,'')) = ?`+mntSQL, args...).Scan(&n)
	return n, err
}

func (r *StatsRepo) listCompanyMntSiteNames(projectID, from, toEx, orgID string, planned bool) ([]string, map[string]bool, error) {
	cust := map[string]bool{}
	var names []string
	var rows *sql.Rows
	var err error
	if planned {
		mntSQL, mntArgs := r.filterMnt(companyWeeklyRowFilter(orgID, model.BasisVisit))
		args := append([]interface{}{from, toEx, projectID}, mntArgs...)
		rows, err = r.db.Query(`
			SELECT DISTINCT v.customer_id, COALESCE(NULLIF(TRIM(c.org_name),''), v.customer_id)
			FROM maintenance_visits v
			LEFT JOIN customers c ON c.customer_id = v.customer_id
			WHERE v.visit_date >= ? AND v.visit_date < ?
			  AND TRIM(COALESCE(v.project_id,'')) = ?`+mntSQL+`
			ORDER BY 2`, args...)
	} else {
		mntSQL, mntArgs := r.filterMnt(companyWeeklyRowFilter(orgID, model.BasisComplete))
		args := append([]interface{}{from, toEx, projectID}, mntArgs...)
		rows, err = r.db.Query(`
			SELECT DISTINCT v.customer_id, COALESCE(NULLIF(TRIM(c.org_name),''), v.customer_id)
			FROM maintenance_visits v
			LEFT JOIN customers c ON c.customer_id = v.customer_id
			WHERE COALESCE(v.completed,0)=1
			  AND `+mntDoneDateSQL+` >= ? AND `+mntDoneDateSQL+` < ?
			  AND TRIM(COALESCE(v.project_id,'')) = ?`+mntSQL+`
			ORDER BY 2`, args...)
	}
	if err != nil {
		return nil, cust, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, cust, err
		}
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		cust[id] = true
		names = append(names, name)
	}
	return names, cust, rows.Err()
}

func (r *StatsRepo) listIncompleteMntVisits(from, toEx, orgID string) ([]model.IncompleteMntVisit, error) {
	mntSQL, mntArgs := r.filterMnt(companyWeeklyRowFilter(orgID, model.BasisVisit))
	args := append([]interface{}{from, toEx}, mntArgs...)
	rows, err := r.db.Query(`
		SELECT v.visit_id, COALESCE(c.org_name,''), v.visit_date,
		       COALESCE(v.plan_id,''), COALESCE(v.project_id,'')
		FROM maintenance_visits v
		LEFT JOIN customers c ON c.customer_id = v.customer_id
		WHERE COALESCE(NULLIF(TRIM(v.completed_date),''), v.visit_date) >= ?
		  AND COALESCE(NULLIF(TRIM(v.completed_date),''), v.visit_date) < ?
		  AND COALESCE(v.completed,0)=0`+companyWeeklyProjectTestSQL("v.project_id")+mntSQL+`
		ORDER BY v.visit_date, c.org_name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.IncompleteMntVisit
	for rows.Next() {
		var v model.IncompleteMntVisit
		if err := rows.Scan(&v.VisitID, &v.OrgName, &v.VisitDate, &v.PlanID, &v.ProjectID); err != nil {
			return nil, err
		}
		v.Href = "/maintenance"
		if v.PlanID != "" {
			v.Href = "/maintenance/" + v.PlanID
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r *StatsRepo) countCompanyASDone(projectID, from, toEx, orgID string) (int, error) {
	asSQL, asArgs := r.filterAS(companyWeeklyRowFilter(orgID, model.BasisComplete))
	var n int
	args := append([]interface{}{from, toEx, projectID}, asArgs...)
	err := r.db.QueryRow(`
		SELECT COUNT(*) FROM as_receipts ar
		LEFT JOIN assets a ON a.asset_id = ar.asset_id
		WHERE TRIM(COALESCE(ar.complete_datetime,'')) != ''
		  AND ar.complete_datetime >= ? AND ar.complete_datetime < ?
		  AND TRIM(COALESCE(ar.project_id,'')) = ?`+asSQL, args...).Scan(&n)
	return n, err
}

func (r *StatsRepo) listCompanyAdminDone(projectID, from, toEx, orgID string) ([]adminLine, error) {
	adminSQL, adminArgs := r.filterAdmin(companyWeeklyAdminFilter(orgID, model.BasisComplete))
	lines, err := r.queryAdminLines(`
		SELECT t.task_id, t.title, `+adminTaskCompleteDateSQL+`, COALESCE(t.project_id,''),
		       COALESCE(t.parent_task_id,''), COALESCE(t.recurrence_role,''), COALESCE(t.customer_id,''),
		       COALESCE(t.work_type,''), COALESCE(pt.title,'')
		FROM work_tasks t
		LEFT JOIN work_tasks pt ON pt.task_id = t.parent_task_id
		WHERE TRIM(COALESCE(t.category_code,''))='' AND `+companyWeeklyAdminTypesSQL+SQLRecurrenceWorkUnit+adminSQL+`
		  AND t.status = 'complete'
		  AND `+adminTaskCompleteDateSQL+` >= date(?) AND `+adminTaskCompleteDateSQL+` < date(?)
		  AND TRIM(COALESCE(t.project_id,'')) = ?
		ORDER BY `+adminTaskCompleteDateSQL+`, t.title`, append(append([]interface{}{}, adminArgs...), from, toEx, projectID)...)
	if err != nil {
		return nil, err
	}
	return lines, nil
}

// weeklyPlanOpenEx 95-214: 일반 업무·세부 조치 계획은 차주 이후 날짜도 상한 없이 계획에 넣는다(줄에 (M/D) 표기).
// 완료·취소되면 조회에서 빠진다. 정기점검·AS 후속·반복 업무(recurrence)는 종전대로 차주 한 주만.
const weeklyPlanOpenEx = "9999-12-31"

func companyAdminPlanDateSQL() string {
	return `CASE WHEN COALESCE(t.recurrence_role,'')='occurrence'
		THEN NULLIF(TRIM(t.work_date),'')
		ELSE COALESCE(NULLIF(TRIM(t.work_date),''), NULLIF(TRIM(t.due_date),'')) END`
}

func (r *StatsRepo) listCompanyAdminPlan(projectID, from, toEx, orgID string) ([]adminLine, error) {
	return r.listCompanyAdminPlanX(projectID, from, toEx, "", orgID)
}

// listCompanyAdminPlanOpen 95-214: 차주 이후 날짜도 상한 없이 넣는다. 단, 정해진 날 반복되는 업무(recurrence)는
// 차주 한 주 안의 것만 종전대로 넣고 차주 이후는 뺀다.
func (r *StatsRepo) listCompanyAdminPlanOpen(projectID, from, windowToEx, orgID string) ([]adminLine, error) {
	return r.listCompanyAdminPlanX(projectID, from, weeklyPlanOpenEx, windowToEx, orgID)
}

func (r *StatsRepo) listCompanyAdminPlanX(projectID, from, toEx, recurToEx, orgID string) ([]adminLine, error) {
	d := companyAdminPlanDateSQL()
	recurSQL, recurArgs := "", []interface{}{}
	if recurToEx != "" {
		recurSQL = " AND (COALESCE(t.recurrence_role,'')='' OR " + d + " < ?)"
		recurArgs = append(recurArgs, recurToEx)
	}
	adminSQL, adminArgs := r.filterAdmin(companyWeeklyAdminFilter(orgID, model.BasisVisit))
	lines, err := r.queryAdminLines(`
		SELECT t.task_id, t.title, COALESCE(`+d+`,''), COALESCE(t.project_id,''),
		       COALESCE(t.parent_task_id,''), COALESCE(t.recurrence_role,''), COALESCE(t.customer_id,''),
		       COALESCE(t.work_type,''), COALESCE(pt.title,'')
		FROM work_tasks t
		LEFT JOIN work_tasks pt ON pt.task_id = t.parent_task_id
		WHERE TRIM(COALESCE(t.category_code,''))='' AND `+companyWeeklyAdminTypesSQL+SQLRecurrenceWorkUnit+adminSQL+`
		  AND t.status NOT IN ('complete','cancelled')
		  AND TRIM(COALESCE(`+d+`,'')) != ''
		  AND `+d+` >= ? AND `+d+` < ?`+recurSQL+`
		  AND TRIM(COALESCE(t.project_id,'')) = ?
		ORDER BY `+d+`, t.title`, append(append(append([]interface{}{}, adminArgs...), from, toEx), append(recurArgs, projectID)...)...)
	if err != nil {
		return nil, err
	}
	return lines, nil
}

// dropHasPlan 95-213: 차주 업무 계획이 있는 업무는 이월 줄에서 뺀다(같은 업무는 차주에 한 번만).
func dropHasPlan(lines []adminLine, has map[string]bool) []adminLine {
	if len(has) == 0 {
		return lines
	}
	var out []adminLine
	for _, a := range lines {
		if has[strings.TrimSpace(a.ID)] {
			continue
		}
		out = append(out, a)
	}
	return out
}

func (r *StatsRepo) listCompanyAdminCarry(projectID, weekFrom, planFrom, orgID string) ([]adminLine, error) {
	d := companyAdminPlanDateSQL()
	f := r.attachMetrics(model.StatsMeetingFilter{OrgID: orgID, ExcludeSalesActivity: true, SkipProjectKind: true})
	orgSQL, orgArgs := mustOrgSQL("t", f.OrgID)
	adminSQL := ` AND TRIM(COALESCE(t.source_type,'')) NOT IN ('as','maintenance','sales_activity')` +
		companyWeeklyProjectTestSQL("t.project_id") + orgSQL + statsTestSQL("t", f)
	lines, err := r.queryAdminLines(`
		SELECT t.task_id, t.title, COALESCE(`+d+`,''), COALESCE(t.project_id,''),
		       COALESCE(t.parent_task_id,''), COALESCE(t.recurrence_role,''), COALESCE(t.customer_id,''),
		       COALESCE(t.work_type,''), COALESCE(pt.title,'')
		FROM work_tasks t
		LEFT JOIN work_tasks pt ON pt.task_id = t.parent_task_id
		WHERE TRIM(COALESCE(t.category_code,''))='' AND `+companyWeeklyAdminTypesSQL+SQLRecurrenceWorkUnit+adminSQL+`
		  AND t.status NOT IN ('complete','cancelled')
		  AND TRIM(COALESCE(t.project_id,'')) = ?
		  AND (
		        TRIM(COALESCE(`+d+`,'')) = ''
		     OR date(`+d+`) < date(?)
		  )
		ORDER BY `+d+`, t.title`, append(append([]interface{}{}, orgArgs...), projectID, planFrom)...)
	if err != nil {
		return nil, err
	}
	for i := range lines {
		if n := delayWeeks(lines[i].Date, weekFrom); n >= 1 {
			lines[i].DelayN = n
		}
	}
	return lines, nil
}

func delayWeeks(date, weekFrom string) int {
	d, err1 := time.ParseInLocation("2006-01-02", firstISODay(date), time.Local)
	w, err2 := time.ParseInLocation("2006-01-02", firstISODay(weekFrom), time.Local)
	if err1 != nil || err2 != nil || !d.Before(w) {
		return 0
	}
	return int(w.Sub(d).Hours()/24) / 7
}

func firstISODay(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

func (r *StatsRepo) listCompanyASOpen(projectID, orgID string, p model.CompanyWeeklyPeriod) (asOpenSummary, error) {
	if p.Future {
		return asOpenSummary{}, nil // 아직 시작하지 않은 주에는 「AS 진행」 문구도 만들지 않는다
	}
	asSQL, asArgs := r.filterAS(companyWeeklyRowFilter(orgID, model.BasisReceipt))
	rows, err := r.db.Query(`
		SELECT COALESCE(NULLIF(TRIM(c.org_name),''), COALESCE(ar.as_number,''), ar.as_id),
		       COALESCE(ar.symptom,'')
		FROM as_receipts ar
		LEFT JOIN assets a ON a.asset_id = ar.asset_id
		LEFT JOIN customers c ON c.customer_id = ar.customer_id
		WHERE TRIM(COALESCE(ar.project_id,'')) = ?`+weeklyASOpenAsOfSQL+weeklyStatASCancelledSQL+asSQL+`
		ORDER BY ar.receipt_datetime DESC`, append([]interface{}{projectID, p.PrevToEx, p.PrevToEx}, asArgs...)...)
	if err != nil {
		return asOpenSummary{}, err
	}
	defer rows.Close()
	var parts []string
	n := 0
	for rows.Next() {
		var cust, symptom string
		if err := rows.Scan(&cust, &symptom); err != nil {
			return asOpenSummary{}, err
		}
		n++
		if len(parts) >= 6 {
			continue
		}
		cust = strings.TrimSpace(cust)
		symptom = truncateRunes(strings.TrimSpace(strings.ReplaceAll(symptom, "\n", " ")), 20)
		if cust != "" {
			parts = append(parts, cust)
		}
		if symptom != "" {
			parts = append(parts, symptom)
		}
	}
	return asOpenSummary{N: n, Detail: strings.Join(parts, " · ")}, rows.Err()
}

func (r *StatsRepo) listCompanyASNextActionPlan(projectID, from, toEx, orgID string) ([]adminLine, error) {
	asSQL, asArgs := r.filterAS(companyWeeklyRowFilter(orgID, model.BasisReceipt))
	rows, err := r.db.Query(`
		SELECT ar.as_id, COALESCE(NULLIF(TRIM(c.org_name),''), COALESCE(ar.as_number,''), ar.as_id),
		       MAX(ap.next_action_date)
		FROM as_receipts ar
		LEFT JOIN assets a ON a.asset_id = ar.asset_id
		LEFT JOIN customers c ON c.customer_id = ar.customer_id
		INNER JOIN as_processes ap ON ap.as_id = ar.as_id
		WHERE TRIM(COALESCE(ar.complete_datetime,'')) = ''
		  AND TRIM(COALESCE(ap.next_action_date,'')) != ''
		  AND ap.next_action_date >= ? AND ap.next_action_date < ?
		  AND TRIM(COALESCE(ar.project_id,'')) = ?`+asSQL+`
		GROUP BY ar.as_id
		ORDER BY 3`, append([]interface{}{from, toEx, projectID}, asArgs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []adminLine
	for rows.Next() {
		var id, name, date string
		if err := rows.Scan(&id, &name, &date); err != nil {
			return nil, err
		}
		out = append(out, adminLine{ID: id, Title: "AS 후속 " + name, Date: date, ProjectID: projectID, WorkType: "as"})
	}
	return out, rows.Err()
}

func (r *StatsRepo) queryAdminLines(q string, args ...interface{}) ([]adminLine, error) {
	rows, err := r.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []adminLine
	for rows.Next() {
		var a adminLine
		if err := rows.Scan(&a.ID, &a.Title, &a.Date, &a.ProjectID, &a.ParentID, &a.Role, &a.CustomerID, &a.WorkType, &a.ParentTitle); err != nil {
			return nil, err
		}
		if a.WorkType == model.WBWorkProjectWork {
			a.Title = formatProjectWorkLine(a.Title, r.taskSiteNames(a.ID), a.Date)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 95-270 5-2: 업무명 — 내용 요약. 내용이 다른 같은 업무명은 별도 줄이 된다(합침 키가 문구 전체).
	var ids []string
	for _, a := range out {
		if isTaskAdminLine(a) {
			ids = append(ids, a.ID)
		}
	}
	desc := r.taskDescriptions(ids)
	for i := range out {
		if isTaskAdminLine(out[i]) {
			out[i].Title = weeklyLineText(out[i].Title, desc[strings.TrimSpace(out[i].ID)])
		}
	}
	return out, nil
}

func (r *StatsRepo) listCompanyUnassigned(p model.CompanyWeeklyPeriod, mapped map[string]bool, orgID string) ([]model.CompanyWeeklyUnassigned, error) {
	var out []model.CompanyWeeklyUnassigned
	seen := map[string]bool{}
	addIf := func(row model.CompanyWeeklyUnassigned) {
		key := row.Kind + ":" + strings.TrimSpace(row.ID)
		if seen[key] {
			return
		}
		pid := strings.TrimSpace(row.ProjectID)
		if row.MatchPending {
			row.Reason = model.UnassignedReasonMatchPending
		} else if pid != "" && mapped[pid] {
			return
		} else if pid == "" {
			row.Reason = model.UnassignedReasonNoProject
		} else {
			row.Reason = model.UnassignedReasonNoRow
		}
		seen[key] = true
		out = append(out, row)
	}

	mntDoneF := companyWeeklyRowFilter(orgID, model.BasisComplete)
	mntDoneF.SkipOrg = true
	mntDoneSQL, mntDoneArgs := r.filterMnt(mntDoneF)
	actSQL, actArgs := companyWeeklyMntActorSQL(orgID)
	mntDoneSQL += actSQL + companyWeeklyProjectTestSQL("v.project_id")
	mntDoneArgs = append(mntDoneArgs, actArgs...)

	asDoneSQL, asDoneArgs := r.filterAS(companyWeeklyRowFilter(orgID, model.BasisComplete))
	asDoneSQL += companyWeeklyProjectTestSQL("ar.project_id")
	adminDoneSQL, adminDoneArgs := r.filterAdmin(companyWeeklyAdminFilter(orgID, model.BasisComplete))
	adminDoneSQL += companyWeeklyProjectTestSQL("t.project_id")

	mntPlanF := companyWeeklyRowFilter(orgID, model.BasisVisit)
	mntPlanF.SkipOrg = true
	mntPlanSQL, mntPlanArgs := r.filterMnt(mntPlanF)
	mntPlanSQL += actSQL + companyWeeklyProjectTestSQL("v.project_id")
	mntPlanArgs = append(mntPlanArgs, actArgs...)
	adminPlanSQL, adminPlanArgs := r.filterAdmin(companyWeeklyAdminFilter(orgID, model.BasisVisit))
	adminPlanSQL += companyWeeklyProjectTestSQL("t.project_id")

	vrows, err := r.db.Query(`
		SELECT v.visit_id, COALESCE(c.org_name,''), `+mntDoneDateSQL+`, COALESCE(v.project_id,''), COALESCE(p.name,''), COALESCE(v.plan_id,''), COALESCE(v.assignee,''),
		       COALESCE(p.org_id,''), COALESCE(NULLIF(TRIM(p.project_kind),''),'maintenance')
		FROM maintenance_visits v
		LEFT JOIN customers c ON c.customer_id = v.customer_id
		LEFT JOIN work_projects p ON p.project_id = v.project_id
		WHERE COALESCE(v.completed,0)=1
		  AND `+mntDoneDateSQL+` >= ? AND `+mntDoneDateSQL+` < ?`+mntDoneSQL,
		append([]interface{}{p.PrevFrom, p.PrevToEx}, mntDoneArgs...)...)
	if err != nil {
		return nil, err
	}
	for vrows.Next() {
		var id, org, date, pid, pname, planID, asg, porg, pkind string
		if err := vrows.Scan(&id, &org, &date, &pid, &pname, &planID, &asg, &porg, &pkind); err != nil {
			vrows.Close()
			return nil, err
		}
		href := "/maintenance"
		if planID != "" {
			href = "/maintenance/" + planID
		}
		addIf(model.CompanyWeeklyUnassigned{
			Kind: model.ScopeWorkMaintenance, KindLabel: "정기점검",
			ID: id, Title: firstNonEmpty(org, id), Date: date, ProjectID: pid, ProjectName: pname,
			ProjectOrgID: porg, ProjectKind: pkind,
			Href: href, Bucket: "prev", BucketLabel: "전주 완료", Assignee: asg,
		})
	}
	vrows.Close()

	arows, err := r.db.Query(`
		SELECT ar.as_id, COALESCE(ar.as_number,''), COALESCE(c.org_name,''), date(ar.complete_datetime),
		       COALESCE(ar.project_id,''), COALESCE(p.name,''), COALESCE(ar.assigned_to,''), COALESCE(ar.assigned_user_id,''),
		       COALESCE(p.org_id,''), COALESCE(NULLIF(TRIM(p.project_kind),''),'maintenance')
		FROM as_receipts ar
		LEFT JOIN customers c ON c.customer_id = ar.customer_id
		LEFT JOIN work_projects p ON p.project_id = ar.project_id
		WHERE TRIM(COALESCE(ar.complete_datetime,'')) != ''
		  AND ar.complete_datetime >= ? AND ar.complete_datetime < ?`+asDoneSQL,
		append([]interface{}{p.PrevFrom, p.PrevToEx}, asDoneArgs...)...)
	if err != nil {
		return nil, err
	}
	for arows.Next() {
		var id, num, org, date, pid, pname, asg, auid, porg, pkind string
		if err := arows.Scan(&id, &num, &org, &date, &pid, &pname, &asg, &auid, &porg, &pkind); err != nil {
			arows.Close()
			return nil, err
		}
		addIf(model.CompanyWeeklyUnassigned{
			Kind: model.ScopeWorkAS, KindLabel: "AS",
			ID: id, Title: firstNonEmpty(org, num), Date: date, ProjectID: pid, ProjectName: pname,
			ProjectOrgID: porg, ProjectKind: pkind,
			Href: model.ASOpenHref(id), Bucket: "prev", BucketLabel: "전주 완료",
			Assignee: asg, AssigneeUserID: auid,
		})
	}
	arows.Close()

	trows, err := r.db.Query(`
		SELECT t.task_id, t.title, `+adminTaskCompleteDateSQL+`, COALESCE(t.project_id,''), COALESCE(p.name,''), COALESCE(t.work_type,''),
		       COALESCE(t.assignee,''), COALESCE(t.assignee_user_id,''),
		       COALESCE(p.org_id,''), COALESCE(NULLIF(TRIM(p.project_kind),''),'maintenance'),
		       COALESCE(t.project_match_pending,0)
		FROM work_tasks t
		LEFT JOIN work_projects p ON p.project_id = t.project_id
		WHERE TRIM(COALESCE(t.category_code,''))='' AND `+companyWeeklyAdminTypesSQL+SQLRecurrenceWorkUnit+adminDoneSQL+`
		  AND t.status = 'complete'
		  AND `+adminTaskCompleteDateSQL+` >= date(?) AND `+adminTaskCompleteDateSQL+` < date(?)`,
		append(append([]interface{}{}, adminDoneArgs...), p.PrevFrom, p.PrevToEx)...)
	if err != nil {
		return nil, err
	}
	for trows.Next() {
		var id, title, date, pid, pname, wtype, asg, auid, porg, pkind string
		var pending int
		if err := trows.Scan(&id, &title, &date, &pid, &pname, &wtype, &asg, &auid, &porg, &pkind, &pending); err != nil {
			trows.Close()
			return nil, err
		}
		label := companyWeeklyTaskKindLabel(wtype)
		if wtype == model.WBWorkProjectWork {
			title = formatProjectWorkLine(title, r.taskSiteNames(id), date)
		}
		addIf(model.CompanyWeeklyUnassigned{
			Kind: model.ScopeWorkAdmin, KindLabel: label,
			ID: id, Title: title, Date: date, ProjectID: pid, ProjectName: pname,
			ProjectOrgID: porg, ProjectKind: pkind, MatchPending: pending != 0,
			Href: model.WorkTaskOpenHref(id, wtype), Bucket: "prev", BucketLabel: "전주 완료",
			Assignee: asg, AssigneeUserID: auid,
		})
	}
	trows.Close()

	prows, err := r.db.Query(`
		SELECT v.visit_id, COALESCE(c.org_name,''), v.visit_date, COALESCE(v.project_id,''), COALESCE(p.name,''), COALESCE(v.plan_id,''), COALESCE(v.assignee,''),
		       COALESCE(p.org_id,''), COALESCE(NULLIF(TRIM(p.project_kind),''),'maintenance')
		FROM maintenance_visits v
		LEFT JOIN customers c ON c.customer_id = v.customer_id
		LEFT JOIN work_projects p ON p.project_id = v.project_id
		WHERE v.visit_date >= ? AND v.visit_date < ?`+mntPlanSQL,
		append([]interface{}{p.ThisFrom, p.ThisToEx}, mntPlanArgs...)...)
	if err != nil {
		return nil, err
	}
	for prows.Next() {
		var id, org, date, pid, pname, planID, asg, porg, pkind string
		if err := prows.Scan(&id, &org, &date, &pid, &pname, &planID, &asg, &porg, &pkind); err != nil {
			prows.Close()
			return nil, err
		}
		href := "/maintenance"
		if planID != "" {
			href = "/maintenance/" + planID
		}
		addIf(model.CompanyWeeklyUnassigned{
			Kind: model.ScopeWorkMaintenance, KindLabel: "정기점검",
			ID: id, Title: firstNonEmpty(org, id), Date: date, ProjectID: pid, ProjectName: pname,
			ProjectOrgID: porg, ProjectKind: pkind,
			Href: href, Bucket: "plan", BucketLabel: "금주 계획", Assignee: asg,
		})
	}
	prows.Close()

	crows, err := r.db.Query(`
		SELECT t.task_id, t.title, COALESCE(`+companyAdminPlanDateSQL()+`,''), COALESCE(t.project_id,''), COALESCE(p.name,''),
		       CASE WHEN TRIM(COALESCE(`+companyAdminPlanDateSQL()+`,'')) != '' AND date(`+companyAdminPlanDateSQL()+`) >= date('`+p.ThisFrom+`') AND date(`+companyAdminPlanDateSQL()+`) < date('`+p.ThisToEx+`') THEN 'plan' ELSE 'carry' END,
		       COALESCE(t.work_type,''), COALESCE(t.assignee,''), COALESCE(t.assignee_user_id,''),
		       COALESCE(p.org_id,''), COALESCE(NULLIF(TRIM(p.project_kind),''),'maintenance'),
		       COALESCE(t.project_match_pending,0)
		FROM work_tasks t
		LEFT JOIN work_projects p ON p.project_id = t.project_id
		WHERE TRIM(COALESCE(t.category_code,''))='' AND `+companyWeeklyAdminTypesSQL+SQLRecurrenceWorkUnit+adminPlanSQL+`
		  AND t.status NOT IN ('complete','cancelled')
		  AND (
		        TRIM(COALESCE(`+companyAdminPlanDateSQL()+`,'')) = ''
		     OR date(`+companyAdminPlanDateSQL()+`) < date(?)
		     OR (date(`+companyAdminPlanDateSQL()+`) >= date(?) AND date(`+companyAdminPlanDateSQL()+`) < date(?))
		  )`,
		append(append([]interface{}{}, adminPlanArgs...), p.ThisFrom, p.ThisFrom, p.ThisToEx)...)
	if err != nil {
		return nil, err
	}
	for crows.Next() {
		var id, title, date, pid, pname, bucket, wtype, asg, auid, porg, pkind string
		var pending int
		if err := crows.Scan(&id, &title, &date, &pid, &pname, &bucket, &wtype, &asg, &auid, &porg, &pkind, &pending); err != nil {
			crows.Close()
			return nil, err
		}
		label := "금주 계획"
		if bucket == "carry" {
			label = "이월"
		}
		kindLabel := companyWeeklyTaskKindLabel(wtype)
		if wtype == model.WBWorkProjectWork {
			title = formatProjectWorkLine(title, r.taskSiteNames(id), date)
		}
		addIf(model.CompanyWeeklyUnassigned{
			Kind: model.ScopeWorkAdmin, KindLabel: kindLabel,
			ID: id, Title: title, Date: date, ProjectID: pid, ProjectName: pname,
			ProjectOrgID: porg, ProjectKind: pkind, MatchPending: pending != 0,
			Href: model.WorkTaskOpenHref(id, wtype), Bucket: bucket, BucketLabel: label,
			Assignee: asg, AssigneeUserID: auid,
		})
	}
	crows.Close()

	incSQL, incArgs := r.filterMnt(mntPlanF)
	incSQL += actSQL + companyWeeklyProjectTestSQL("v.project_id")
	incArgs = append(incArgs, actArgs...)
	irows, err := r.db.Query(`
		SELECT v.visit_id, COALESCE(c.org_name,''), v.visit_date, COALESCE(v.project_id,''), COALESCE(p.name,''), COALESCE(v.plan_id,''), COALESCE(v.assignee,''),
		       COALESCE(p.org_id,''), COALESCE(NULLIF(TRIM(p.project_kind),''),'maintenance')
		FROM maintenance_visits v
		LEFT JOIN customers c ON c.customer_id = v.customer_id
		LEFT JOIN work_projects p ON p.project_id = v.project_id
		WHERE COALESCE(v.completed,0)=0
		  AND v.visit_date >= ? AND v.visit_date < ?`+incSQL,
		append([]interface{}{p.PrevFrom, p.ThisToEx}, incArgs...)...)
	if err != nil {
		return nil, err
	}
	for irows.Next() {
		var id, org, date, pid, pname, planID, asg, porg, pkind string
		if err := irows.Scan(&id, &org, &date, &pid, &pname, &planID, &asg, &porg, &pkind); err != nil {
			irows.Close()
			return nil, err
		}
		href := "/maintenance"
		if planID != "" {
			href = "/maintenance/" + planID
		}
		bucket, blab := "plan", "금주 계획"
		if date < p.ThisFrom {
			bucket, blab = "carry", "미완료"
		}
		addIf(model.CompanyWeeklyUnassigned{
			Kind: model.ScopeWorkMaintenance, KindLabel: "정기점검",
			ID: id, Title: firstNonEmpty(org, id), Date: date, ProjectID: pid, ProjectName: pname,
			ProjectOrgID: porg, ProjectKind: pkind,
			Href: href, Bucket: bucket, BucketLabel: blab, Assignee: asg,
		})
	}
	irows.Close()
	r.fillUnassignedProductLabels(out)
	// 95-270 5-2: 업무(행정/지원/작업/영업) 줄에 쓸 내용 요약.
	var tids []string
	for _, u := range out {
		if u.Kind == model.ScopeWorkAdmin {
			tids = append(tids, u.ID)
		}
	}
	if descs := r.taskDescriptions(tids); len(descs) > 0 {
		for i := range out {
			if out[i].Kind == model.ScopeWorkAdmin {
				out[i].Summary = weeklyContentSummary(descs[strings.TrimSpace(out[i].ID)])
			}
		}
	}
	return out, nil
}

func (r *StatsRepo) taskSiteNames(taskID string) []string {
	rows, err := r.db.Query(`
		SELECT COALESCE(NULLIF(TRIM(c.org_name),''), wts.customer_id)
		FROM work_task_sites wts
		LEFT JOIN customers c ON c.customer_id = wts.customer_id
		WHERE wts.task_id=?
		ORDER BY 1`, taskID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return names
		}
		names = append(names, n)
	}
	return names
}

func formatProjectWorkLine(title string, names []string, _ string) string {
	title = strings.TrimSpace(title)
	names = uniqSortedNames(names)
	if len(names) == 0 {
		return title
	}
	shown := names
	extra := 0
	if len(shown) > 2 {
		extra = len(shown) - 2
		shown = shown[:2]
	}
	core := title + "(" + strings.Join(shown, "·")
	if extra > 0 {
		core += fmt.Sprintf(" 외 %d곳", extra)
	}
	return core + ")"
}

func (r *StatsRepo) DiagnoseCompanyWeeklyUnassigned(anchor time.Time, orgID string) ([]model.CompanyWeeklyExclusion, error) {
	orgID, err := reportOrgID(orgID)
	if err != nil {
		return nil, err
	}
	draft, err := r.BuildCompanyWeeklyDraftOrg(anchor, orgID)
	if err != nil {
		return nil, err
	}
	kept := map[string]bool{}
	for _, u := range draft.Unassigned {
		kept[u.Kind+":"+u.ID] = true
	}
	p := draft.Period
	var out []model.CompanyWeeklyExclusion
	add := func(kind, id, title, date string, reasons []string) {
		if len(reasons) == 0 || kept[kind+":"+id] {
			return
		}
		out = append(out, model.CompanyWeeklyExclusion{
			ID: id, Kind: kind, Title: title, Date: date, Reasons: strings.Join(reasons, " · "),
		})
	}

	arows, err := r.db.Query(`
		SELECT ar.as_id, COALESCE(ar.as_number,''), COALESCE(c.org_name,''), date(ar.complete_datetime),
		       COALESCE(ar.org_id,''), COALESCE(ar.is_test,0), COALESCE(ar.project_id,''),
		       COALESCE(p.org_id,''), COALESCE(p.project_kind,''), COALESCE(p.is_test,0), COALESCE(ar.data_origin,'app')
		FROM as_receipts ar
		LEFT JOIN customers c ON c.customer_id = ar.customer_id
		LEFT JOIN work_projects p ON p.project_id = ar.project_id
		WHERE TRIM(COALESCE(ar.complete_datetime,'')) != ''
		  AND ar.complete_datetime >= ? AND ar.complete_datetime < ?`, p.PrevFrom, p.PrevToEx)
	if err != nil {
		return nil, err
	}
	for arows.Next() {
		var id, num, cust, date, aorg, pid, porg, pkind, origin string
		var atest, ptest int
		if err := arows.Scan(&id, &num, &cust, &date, &aorg, &atest, &pid, &porg, &pkind, &ptest, &origin); err != nil {
			arows.Close()
			return nil, err
		}
		var rs []string
		if orgID != OrgAll && strings.TrimSpace(aorg) != "" && strings.TrimSpace(aorg) != orgID {
			rs = append(rs, "조직")
		}
		if atest == 1 || ptest == 1 {
			rs = append(rs, "테스트")
		}
		if pid != "" && pkind != "" && pkind != model.ProjectKindMaintenance {
			rs = append(rs, "종류:"+pkind)
		}
		if origin == "import" {
			rs = append(rs, "가져오기")
		}
		if pid != "" {
			mapped := false
			for _, row := range draft.Rows {
				if row.ProjectID == pid {
					mapped = true
					break
				}
			}
			if mapped {
				rs = append(rs, "행에포함")
			}
		}
		if len(rs) == 0 {
			rs = append(rs, "기간외또는담당")
		}
		add(model.ScopeWorkAS, id, firstNonEmpty(cust, num), date, rs)
	}
	arows.Close()

	vrows, err := r.db.Query(`
		SELECT v.visit_id, COALESCE(c.org_name,''), v.visit_date, COALESCE(mp.org_id,''), COALESCE(v.is_test,0),
		       COALESCE(v.project_id,''), COALESCE(p.org_id,''), COALESCE(p.project_kind,''), COALESCE(p.is_test,0),
		       COALESCE(v.assignee,''), COALESCE(v.completed,0)
		FROM maintenance_visits v
		LEFT JOIN customers c ON c.customer_id = v.customer_id
		LEFT JOIN maintenance_plans mp ON mp.plan_id = v.plan_id
		LEFT JOIN work_projects p ON p.project_id = v.project_id
		WHERE v.visit_date >= ? AND v.visit_date < ?`, p.PrevFrom, p.ThisToEx)
	if err != nil {
		return nil, err
	}
	for vrows.Next() {
		var id, cust, date, morg, pid, porg, pkind, asg string
		var vtest, ptest, done int
		if err := vrows.Scan(&id, &cust, &date, &morg, &vtest, &pid, &porg, &pkind, &ptest, &asg, &done); err != nil {
			vrows.Close()
			return nil, err
		}
		var rs []string
		if orgID != OrgAll && strings.TrimSpace(morg) != "" && strings.TrimSpace(morg) != orgID {
			rs = append(rs, "조직(계획)")
		}
		if vtest == 1 || ptest == 1 {
			rs = append(rs, "테스트")
		}
		if pid != "" && pkind != "" && pkind != model.ProjectKindMaintenance {
			rs = append(rs, "종류:"+pkind)
		}
		if done == 0 && date < p.ThisFrom {
			rs = append(rs, "미완료")
		}
		if pid != "" {
			for _, row := range draft.Rows {
				if row.ProjectID == pid {
					rs = append(rs, "행에포함")
					break
				}
			}
		}
		if len(rs) == 0 {
			rs = append(rs, "기간외또는담당")
		}
		add(model.ScopeWorkMaintenance, id, firstNonEmpty(cust, id), date, rs)
	}
	vrows.Close()
	return out, nil
}

// WeeklyTaskLinks 95-227: 주간 보고서 줄의 업무 ID → 열 수 있는 화면 주소.
// 점검 방문 업무는 방문 화면(조직 구분 없이 열림), AS 는 AS 조치 화면, 그 밖은 업무 화면.
func (r *StatsRepo) WeeklyTaskLinks(ids []string, orgID string) (map[string]string, error) {
	out := map[string]string{}
	orgID, err := reportOrgID(orgID) // 보고서 조직의 업무만 링크를 만든다
	if err != nil {
		return out, err
	}
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		var wtype, stype, sid string
		if err := r.db.QueryRow(`SELECT COALESCE(work_type,''), COALESCE(source_type,''), COALESCE(source_id,'') FROM work_tasks WHERE task_id=? AND org_id=?`, id, orgID).Scan(&wtype, &stype, &sid); err != nil {
			continue
		}
		switch {
		case stype == "maintenance" && sid != "":
			out[id] = "/maintenance/visits/" + sid
		case stype == "as" && sid != "":
			asID := sid
			var found string
			if r.db.QueryRow(`SELECT as_id FROM as_receipts WHERE as_id=? OR as_number=? LIMIT 1`, sid, sid).Scan(&found) == nil && found != "" {
				asID = found
			}
			out[id] = model.ASOpenHref(asID)
		default:
			out[id] = model.WorkTaskOpenHref(id, wtype)
		}
	}
	return out, nil
}

// listAddableOrgProjects 95-266: 보고 행이 하나도 없는 조직용. 이 조직 소유의 진행 중 사업(테스트 제외)을 돌려준다.
// 시드를 만들지 않고 사용자가 한 번에 행으로 추가하도록 안내하는 데만 쓴다.
func (r *StatsRepo) listAddableOrgProjects(orgID string) ([]model.CompanyWeeklyUnassignedProject, error) {
	rows, err := r.db.Query(`
		SELECT project_id, name, COALESCE(NULLIF(TRIM(project_kind),''),'maintenance')
		  FROM work_projects
		 WHERE TRIM(COALESCE(org_id,''))=? AND COALESCE(status,'')='active' AND COALESCE(is_test,0)=0
		 ORDER BY name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.CompanyWeeklyUnassignedProject
	for rows.Next() {
		g := model.CompanyWeeklyUnassignedProject{ProjectOrgID: orgID}
		if err := rows.Scan(&g.ProjectID, &g.ProjectName, &g.ProjectKind); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
