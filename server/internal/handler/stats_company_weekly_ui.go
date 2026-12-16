package handler

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/auditlog"
	"customer-support/internal/hwpx"
	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// attachWeeklyBadges 사업 카드에 하부 업무 배지 요약(「사전GB 12곳」)을 붙인다. 읽기 전용. 95-179D.
func (h *StatsHandler) attachWeeklyBadges(v *weeklyReportView) {
	if h == nil || h.projects == nil || v == nil {
		return
	}
	var ids []string
	seen := map[string]bool{}
	for i := range v.Cards {
		id := strings.TrimSpace(v.Cards[i].ProjectID)
		if v.Cards[i].Kind != "project" || id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	sum, err := h.projects.BadgeSummary(ids)
	if err != nil {
		return
	}
	for i := range v.Cards {
		if v.Cards[i].Kind == "project" {
			v.Cards[i].Badges = sum[v.Cards[i].ProjectID]
		}
	}
}

func (h *StatsHandler) attachWeeklyProgress(v *weeklyReportView) {
	if h == nil || h.projects == nil || v == nil {
		return
	}
	from, to := strings.TrimSpace(v.Draft.Period.PrevFrom), strings.TrimSpace(v.Draft.Period.PrevTo)
	if from == "" || to == "" {
		return
	}
	var ids []string
	seen := map[string]bool{}
	for i := range v.Cards {
		id := strings.TrimSpace(v.Cards[i].ProjectID)
		if v.Cards[i].Kind != "project" || id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	lines, err := h.projects.ProgressLines(ids, from, to, time.Now().Format("2006-01-02"), holidayBiz())
	if err != nil {
		return
	}
	for i := range v.Cards {
		if v.Cards[i].Kind != "project" {
			continue
		}
		b := lines[v.Cards[i].ProjectID]
		v.Cards[i].ProgressLine = b.Text
		v.Cards[i].InputDone = strings.Join(b.InputDone, "\n")
		v.Cards[i].InputNext = strings.Join(b.InputNext, "\n")
	}
}

func (h *StatsHandler) ShowWeeklyReport(c echo.Context) error {
	now := time.Now()
	week := parseWeekMonday(c.QueryParam("week"), now)
	orgs := weeklyVisibleOrgs(c, h)
	if len(orgs) == 0 {
		return echo.ErrForbidden
	}
	orgID, err := weeklySelectedOrg(c, orgs)
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "팀을 찾을 수 없습니다")
	}
	needOrg := orgID == "" || orgID == repository.OrgAll
	v := weeklyReportView{
		Week: week, WeekInfo: repository.WeekInfoOf(week.AddDate(0, 0, -7)), NeedOrg: needOrg,
	}
	tabs, teamsN, cardsN := weeklyTabs(h, orgs, week)
	v.Tabs, v.VisibleTeams, v.VisibleCards = tabs, teamsN, cardsN
	canEdit := canWriteCompanyWeekly(c) && orgID != "" && orgID != repository.OrgAll && weeklyOrgWritable(c, orgID)
	editOn := false
	if !needOrg {
		built, err := buildWeeklyReportView(h.repo, orgID, week, canEdit)
		if err != nil {
			return err
		}
		built.Tabs, built.VisibleTeams, built.VisibleCards = tabs, teamsN, cardsN
		built.CanEdit, built.CanConfirm = canEdit, canEdit
		built.NoChange = c.QueryParam("nochange") == "1"
		v = built
		editOn = weeklyEditOn(c.QueryParam("edit"), v)
		markCardsEditable(&v, editOn)
		h.attachWeeklyProgress(&v)
		h.attachWeeklyBadges(&v)
		if c.QueryParam("debug") == "1" && currentRole(c) == model.RoleVisionAdmin && h.repo != nil {
			v.WeeklyDebug = true
			ex, _ := h.repo.DiagnoseCompanyWeeklyUnassigned(v.Anchor, orgID)
			v.Draft.DebugExclusions = ex
		}
	}
	var projects []model.WorkProject
	var assignees []model.User
	if !needOrg && h.repo != nil {
		projects, _ = h.repo.ListWeeklyModalProjects(orgID)
		assignees = listAssignableForPicker(h.userRepo, c)
	}
	return c.Render(http.StatusOK, "stats/company_weekly.html", attachViewGroup(c, map[string]interface{}{
		"Title": "주간 업무 보고서", "Active": NavStatsWeekly, "View": v,
		"Week": week.Format("2006-01-02"), "PrevWeek": week.AddDate(0, 0, -7).Format("2006-01-02"),
		"NextWeek":        week.AddDate(0, 0, 7).Format("2006-01-02"),
		"ThisWeek":        parseWeekMonday("", now).Format("2006-01-02"),
		"CanExportAll":    weeklyCanExportAll(c),
		"Edit":            editOn,
		"EditOff":         c.QueryParam("edit") == "0",
		"WeeklyProjects":  projects,
		"WeeklyAssignees": assignees,
		"FlashOK":         c.QueryParam("ok"),
		"FlashErr":        c.QueryParam("err"),
		"NeedRow":         c.QueryParam("need_row"),
		"NeedReagg":       c.QueryParam("reagg") == "1",
	}))
}

// weeklyEditOn 95-190: edit=1 이면 편집, edit=0 이면 읽기. 값이 없으면 「작성 중」이고 줄이 있을 때 기본 편집(확정은 읽기).
func weeklyEditOn(param string, v weeklyReportView) bool {
	if !v.CanEdit {
		return false
	}
	switch param {
	case "1":
		return true
	case "0":
		return false
	}
	return v.Status != repository.CompanyWeeklyStatusConfirmed && len(v.Cards) > 0
}

func markCardsEditable(v *weeklyReportView, edit bool) {
	if v == nil || !edit {
		return
	}
	for i := range v.Cards {
		v.Cards[i].Edit = true
	}
}

func (h *StatsHandler) GenerateWeeklyReport(c echo.Context) error {
	if !canWriteCompanyWeekly(c) {
		return echo.ErrForbidden
	}
	week, orgID, err := weeklyWriteTarget(c)
	if err != nil {
		return err
	}
	anchor := companyWeeklyAnchor(week)
	draft, err := h.repo.BuildCompanyWeeklyDraftOrg(anchor, orgID)
	if err != nil {
		return err
	}
	saved, _ := h.repo.GetCompanyWeeklyReport(orgID, draft.Period.Anchor)
	doc := repository.ParseCompanyWeeklyDoc(saved.ContentJSON)
	repository.FillDocFromDraft(&doc, draft)
	if err := h.repo.UpsertCompanyWeeklyReport(orgID, draft.Period.Anchor, draft.Period.SheetNameDefault,
		repository.EncodeCompanyWeeklyDoc(doc), ctxString(c, "user_name"), repository.CompanyWeeklyUpsertSave); err != nil {
		return err
	}
	return c.Redirect(http.StatusSeeOther, weeklyReportURL(week, orgID, false))
}

func (h *StatsHandler) SaveWeeklyReport(c echo.Context) error {
	if !canWriteCompanyWeekly(c) {
		return echo.ErrForbidden
	}
	week, orgID, err := weeklyWriteTarget(c)
	if err != nil {
		return err
	}
	anchor := companyWeeklyAnchor(week)
	draft, err := h.repo.BuildCompanyWeeklyDraftOrg(anchor, orgID)
	if err != nil {
		return err
	}
	saved, _ := h.repo.GetCompanyWeeklyReport(orgID, draft.Period.Anchor)
	doc := repository.ParseCompanyWeeklyDoc(saved.ContentJSON)
	if saved.ReportID != "" && !doc.ActualMatches(draft.Period.PrevFrom) {
		// 95-228: 다른 실적 주용으로 쓰인 사업 행 저장분은 새 주에 이어 붙이지 않는다(팀 전체 글은 화면 입력대로 유지).
		doc.Rows = map[string]repository.CompanyWeeklySavedRow{}
		doc.ActualFrom = draft.Period.PrevFrom
	}
	if doc.Rows == nil {
		doc.Rows = map[string]repository.CompanyWeeklySavedRow{}
	}
	reagg := c.FormValue("reaggregate") == "1"
	_ = c.Request().ParseForm()
	for _, row := range draft.Rows {
		cur := doc.Rows[row.RowKey]
		doneRaw := c.FormValue("done_" + row.RowKey)
		planRaw := c.FormValue("plan_" + row.RowKey)
		autoDone := repository.AutoToLines(row.AutoDone)
		if len(autoDone) == 0 {
			autoDone = repository.SplitWeeklyLinesKeyed(row.PrevText)
		}
		autoPlan := repository.AutoToLines(row.AutoPlan)
		if len(autoPlan) == 0 {
			autoPlan = repository.SplitWeeklyLinesKeyed(row.PlanText)
		}
		// 95-218 ③: 화면에 그려진 줄(자동+저장 합본)과 제출한 글이 정규화 후 같으면 그 구역은 「수정 없음」으로 두고
		// 줄·로그를 건드리지 않는다. 저장 줄이 아직 없는 첫 저장만 자동 줄을 문서에 담는다(종전 동작).
		rowChanged := false
		if reagg {
			shownD := repository.MergeWeeklyLinesKeyed(autoDone, cur.DoneLines, cur.HiddenDone)
			shownP := repository.MergeWeeklyLinesKeyed(autoPlan, cur.PlanLines, cur.HiddenPlan)
			cur.DoneLines = repository.MergeWeeklyLinesKeyed(autoDone, keepManual(cur.DoneLines), cur.HiddenDone)
			cur.PlanLines = repository.MergeWeeklyLinesKeyed(autoPlan, keepManual(cur.PlanLines), cur.HiddenPlan)
			rowChanged = !sameLineTexts(shownD, cur.DoneLines) || !sameLineTexts(shownP, cur.PlanLines)
		} else {
			touch := c.FormValue("touch_"+row.RowKey) == "1"
			restore := c.Request().Form["restore_"+row.RowKey]
			if doneRaw != "" || touch {
				var ch bool
				cur.DoneLines, cur.HiddenDone, ch = applyIfChanged(doneRaw, autoDone, cur.DoneLines, cur.HiddenDone, restore)
				rowChanged = rowChanged || ch
			}
			if planRaw != "" || touch {
				var ch bool
				cur.PlanLines, cur.HiddenPlan, ch = applyIfChanged(planRaw, autoPlan, cur.PlanLines, cur.HiddenPlan, restore)
				rowChanged = rowChanged || ch
			}
		}
		if rowChanged {
			if changed := lineChangeNote(c, row.RowKey); changed != "" {
				cur.LineLog = append(cur.LineLog, repository.CompanyWeeklyLog{
					At: time.Now().Format("2006-01-02 15:04:05"), By: ctxString(c, "user_name"), Text: changed,
				})
			}
		}
		if len(cur.DoneLines) > 0 || cur.Prev == "" {
			cur.Prev = repository.JoinWeeklyLines(cur.DoneLines)
		}
		if len(cur.PlanLines) > 0 || cur.Plan == "" {
			cur.Plan = repository.JoinWeeklyLines(cur.PlanLines)
		}
		need := c.FormValue("need_" + row.RowKey)
		dec := c.FormValue("dec_" + row.RowKey)
		cur.Customer = strings.TrimSpace(c.FormValue("cust_" + row.RowKey))
		cur.Assignee = strings.TrimSpace(c.FormValue("assignee_" + row.RowKey))
		if saved.Status == repository.CompanyWeeklyStatusConfirmed {
			if strings.TrimSpace(need) != strings.TrimSpace(nz(cur.SupportNeeds, cur.Help)) {
				cur.DecisionLog = append(cur.DecisionLog, repository.CompanyWeeklyLog{
					At: time.Now().Format("2006-01-02 15:04:05"), By: ctxString(c, "user_name"), Text: "지원 필요사항",
				})
			}
			if strings.TrimSpace(dec) != strings.TrimSpace(cur.Decision) {
				cur.DecisionLog = append(cur.DecisionLog, repository.CompanyWeeklyLog{
					At: time.Now().Format("2006-01-02 15:04:05"), By: ctxString(c, "user_name"), Text: "주요 의사결정",
				})
			}
		}
		cur.SupportNeeds, cur.Help = need, need
		cur.Decision = dec
		doc.Rows[row.RowKey] = cur
	}
	// 95-192: 팀 전체 금주·차주(폼에 칸이 있을 때만 바꾼다)
	if c.FormValue("touch_team") == "1" {
		doc.TeamDone = repository.SplitWeeklyLines(c.FormValue("team_done"))
		doc.TeamPlan = repository.SplitWeeklyLines(c.FormValue("team_plan"))
	}
	mode := repository.CompanyWeeklyUpsertSave
	contentChanged := repository.EncodeCompanyWeeklyDoc(doc) != saved.ContentJSON
	// 95-218 ③: 이미 저장된 문서와 한 글자도 다르지 않으면 DB에 쓰지 않는다(수정 시각·이력도 그대로).
	if !contentChanged && saved.ReportID != "" {
		u := weeklyReportURL(week, orgID, c.FormValue("edit") == "1") + "&nochange=1"
		return c.Redirect(http.StatusSeeOther, u)
	}
	onlyExtra := false
	if saved.Status == repository.CompanyWeeklyStatusConfirmed && contentChanged {
		onlyExtra = extrasOnlyChanged(saved.ContentJSON, doc)
		if onlyExtra {
			mode = ""
		}
	}
	if mode == "" {
		mode = repository.CompanyWeeklyUpsertSave
		if onlyExtra {
			if err := h.repo.UpsertCompanyWeeklyReport(orgID, draft.Period.Anchor, nz(saved.SheetName, draft.Period.SheetNameDefault),
				repository.EncodeCompanyWeeklyDoc(doc), ctxString(c, "user_name"), repository.CompanyWeeklyUpsertConfirm); err != nil {
				return err
			}
			return c.Redirect(http.StatusSeeOther, weeklyReportURL(week, orgID, c.FormValue("edit") == "1"))
		}
	}
	if err := h.repo.UpsertCompanyWeeklyReport(orgID, draft.Period.Anchor, nz(saved.SheetName, draft.Period.SheetNameDefault),
		repository.EncodeCompanyWeeklyDoc(doc), ctxString(c, "user_name"), repository.CompanyWeeklyUpsertSave); err != nil {
		return err
	}
	return c.Redirect(http.StatusSeeOther, weeklyReportURL(week, orgID, c.FormValue("edit") == "1"))
}

func (h *StatsHandler) ConfirmWeeklyReportUI(c echo.Context) error {
	if !canWriteCompanyWeekly(c) {
		return echo.ErrForbidden
	}
	week, orgID, err := weeklyWriteTarget(c)
	if err != nil {
		return err
	}
	anchor := companyWeeklyAnchor(week)
	p := repository.CompanyWeeklyPeriod(anchor)
	saved, _ := h.repo.GetCompanyWeeklyReport(orgID, p.Anchor)
	// 95-270 5-1: 확정할 때 가상 행(행 없는 사업·기타 업무)을 실제 행으로 저장한다. 키가 같아 저장본·숨긴 줄이 이어지고 재확정해도 중복되지 않는다.
	if draft, derr := h.repo.BuildCompanyWeeklyDraftOrg(anchor, orgID); derr == nil {
		if _, merr := h.repo.MaterializeVirtualWeeklyRows(orgID, draft); merr != nil {
			return merr
		}
	}
	if err := h.repo.UpsertCompanyWeeklyReport(orgID, p.Anchor, nz(saved.SheetName, p.SheetNameDefault),
		saved.ContentJSON, ctxString(c, "user_name"), repository.CompanyWeeklyUpsertConfirm); err != nil {
		return err
	}
	return c.Redirect(http.StatusSeeOther, weeklyReportURL(week, orgID, false))
}

func (h *StatsHandler) SaveWeeklyProgress(c echo.Context) error {
	if !canWriteCompanyWeekly(c) {
		return echo.ErrForbidden
	}
	week, orgID, err := weeklyWriteTarget(c)
	if err != nil {
		return err
	}
	if h.repo.WeeklyProgressMode(orgID) == repository.WeeklyProgressModeAuto {
		return echo.NewHTTPError(http.StatusForbidden, "자동 집계 팀은 진행율을 입력할 수 없습니다")
	}
	done, err := repository.ParseProgressNumber(c.FormValue("done"))
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}
	total, err := repository.ParseProgressNumber(c.FormValue("total"))
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}
	pct, err := repository.ParseProgressPct(c.FormValue("pct"))
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}
	if done != nil && total != nil && c.FormValue("pct") == "" {
		v := repository.ProgressPct(*done, *total)
		pct = &v
	}
	cycle := strings.TrimSpace(c.FormValue("cycle"))
	if cycle == "" {
		cycle = h.repo.WeeklyProgressCycle(orgID)
	}
	switch cycle {
	case "월", "분기", "반기", "연":
	default:
		return echo.NewHTTPError(http.StatusBadRequest, "주기가 올바르지 않습니다")
	}
	anchor := companyWeeklyAnchor(week)
	p := repository.CompanyWeeklyPeriod(anchor)
	saved, _ := h.repo.GetCompanyWeeklyReport(orgID, p.Anchor)
	doc := repository.ParseCompanyWeeklyDoc(saved.ContentJSON)
	now := time.Now().Format("2006-01-02 15:04:05")
	by := ctxString(c, "user_name")
	pr := &repository.CompanyWeeklyProgress{
		Done: done, Total: total, Pct: pct, Cycle: cycle, Memo: strings.TrimSpace(c.FormValue("memo")),
		UpdatedBy: by, UpdatedAt: now,
	}
	if doc.Progress != nil {
		pr.Log = append([]repository.CompanyWeeklyLog{}, doc.Progress.Log...)
	}
	pr.Log = append(pr.Log, repository.CompanyWeeklyLog{At: now, By: by, Text: "진행율"})
	doc.Progress = pr
	mode := repository.CompanyWeeklyUpsertSave
	if saved.ReportID != "" && saved.Status == repository.CompanyWeeklyStatusConfirmed {
		mode = repository.CompanyWeeklyUpsertConfirm
	}
	if err := h.repo.UpsertCompanyWeeklyReport(orgID, p.Anchor, nz(saved.SheetName, p.SheetNameDefault),
		repository.EncodeCompanyWeeklyDoc(doc), by, mode); err != nil {
		return err
	}
	return c.Redirect(http.StatusSeeOther, weeklyReportURL(week, orgID, c.FormValue("edit") == "1"))
}

// weeklyExportViews 엑셀·HWPX 내려받기가 함께 쓰는 보고서 화면 자료(팀 또는 전사).
func (h *StatsHandler) weeklyExportViews(c echo.Context) ([]weeklyReportView, time.Time, string, error) {
	now := time.Now()
	week := parseWeekMonday(c.QueryParam("week"), now)
	orgs := weeklyVisibleOrgs(c, h)
	if len(orgs) == 0 {
		return nil, week, "", echo.ErrForbidden
	}
	scope := strings.TrimSpace(c.QueryParam("scope"))
	var views []weeklyReportView
	if scope == "all" {
		if !weeklyCanExportAll(c) {
			return nil, week, scope, echo.ErrForbidden
		}
		for _, o := range orgs {
			v, err := buildWeeklyReportView(h.repo, o.OrgID, week, false)
			if err != nil {
				return nil, week, scope, err
			}
			views = append(views, v)
		}
	} else {
		orgID, err := weeklySelectedOrg(c, orgs)
		if err != nil || orgID == "" || orgID == repository.OrgAll {
			return nil, week, scope, echo.NewHTTPError(http.StatusForbidden, "조직을 선택하세요")
		}
		v, err := buildWeeklyReportView(h.repo, orgID, week, false)
		if err != nil {
			return nil, week, scope, err
		}
		views = []weeklyReportView{v}
	}
	return views, week, scope, nil
}

func (h *StatsHandler) ExportWeeklyReportSheet(c echo.Context) error {
	views, week, scope, err := h.weeklyExportViews(c)
	if err != nil {
		return err
	}
	data, err := buildCompanyWeeklyTeamWorkbook(views)
	if err != nil {
		return err
	}
	ascii, utf8 := weeklyReportExportNames(views[0], scope == "all")
	accessLog(c, auditlog.Record{
		Action:      auditlog.ActionDownload,
		TargetTable: "company_weekly_report",
		TargetID:    utf8,
		SubjectType: "report",
		SubjectID:   week.Format("2006-01-02"),
		Reason:      fmt.Sprintf("주간업무보고 엑셀 team=%s week=%s", views[0].OrgShort, week.Format("2006-01-02")),
		Result:      auditlog.ResultOK,
	})
	return writeExcelFile(c, data, ascii, utf8)
}

// ExportWeeklyReportSummary 발표 요약 자료(HWPX). 엑셀과 같은 저장된 보고서 내용에서 만든다. 95-190.
func (h *StatsHandler) ExportWeeklyReportSummary(c echo.Context) error {
	views, week, scope, err := h.weeklyExportViews(c)
	if err != nil {
		return err
	}
	data, err := buildWeeklySummaryHWPX(views, scope == "all")
	if err != nil {
		return c.Redirect(http.StatusSeeOther, weeklyReportURL(week, strings.TrimSpace(c.QueryParam("org")), false)+"&err="+url.QueryEscape(err.Error()))
	}
	ascii, utf8 := weeklyReportSummaryNames(views[0], scope == "all")
	accessLog(c, auditlog.Record{
		Action:      auditlog.ActionDownload,
		TargetTable: "company_weekly_report",
		TargetID:    utf8,
		SubjectType: "report",
		SubjectID:   week.Format("2006-01-02"),
		Reason:      fmt.Sprintf("주간업무보고 발표 요약 HWPX team=%s week=%s", views[0].OrgShort, week.Format("2006-01-02")),
		Result:      auditlog.ResultOK,
	})
	// octet-stream: Chrome 이 application/hwp+zip + nosniff 를 위험 파일로 막는다(조치완료보고서와 같은 이유).
	return writeDownloadBytes(c, data, "application/octet-stream", ascii, utf8)
}

func buildWeeklySummaryHWPX(views []weeklyReportView, all bool) ([]byte, error) {
	if len(views) == 0 {
		return nil, fmt.Errorf("발표 요약에 넣을 줄이 없습니다")
	}
	wi := views[0].WeekInfo
	title := "주간 업무 발표 요약"
	if !all {
		title = views[0].OrgShort + " 주간 업무 발표 요약"
	}
	period := fmt.Sprintf("%d년 %d월 %d주차 (%s ~ %s)", wi.Year, wi.Month, wi.WeekN, wi.Monday.Format("2006-01-02"), wi.Sunday.Format("2006-01-02"))
	if note := companyWeeklyMeetingNote(views[0].Draft.Period); note != "" {
		period += " · " + note // 95-250: 회의일 주차 보조 문구
	}
	var teams []hwpx.SummaryTeam
	for _, v := range views {
		t := hwpx.SummaryTeam{Name: v.OrgName}
		if t.Name == "" {
			t.Name = v.OrgShort
		}
		if len(v.TeamDone) > 0 || len(v.TeamPlan) > 0 { // 95-192: 팀 전체를 먼저
			t.Items = append(t.Items, hwpx.SummaryItem{Name: "팀 전체", Done: weeklyLineTexts(v.TeamDone), Plan: weeklyLineTexts(v.TeamPlan)})
		}
		for _, c := range v.Cards {
			if !c.HasContent {
				continue
			}
			name := c.Title
			if c.Kind == "activity" {
				name = weeklyActivityName(name)
			}
			t.Items = append(t.Items, hwpx.SummaryItem{
				Name: name, Assignee: c.Assignee, Customer: c.Customer,
				Done: weeklyLineTexts(c.Done), Plan: weeklyLineTexts(c.Plan), Need: c.Need, Decision: c.Decision,
			})
		}
		teams = append(teams, t)
	}
	return hwpx.BuildWeeklySummary(title, period, teams)
}

func weeklyLineTexts(lines []repository.CompanyWeeklyLine) []string {
	var out []string
	for _, l := range lines {
		if t := strings.TrimSpace(l.Text); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func weeklyReportSummaryNames(v weeklyReportView, all bool) (ascii, utf8 string) {
	wi := v.WeekInfo
	team := v.OrgShort
	if all {
		team = "전사"
	}
	utf8 = fmt.Sprintf("주간업무발표요약_%s_%02d%02d_%d주차.hwpx", team, wi.Year%100, wi.Month, wi.WeekN)
	ascii = fmt.Sprintf("weekly_summary_%02d%02d_w%d.hwpx", wi.Year%100, wi.Month, wi.WeekN)
	return ascii, utf8
}

func weeklyVisibleOrgs(c echo.Context, h *StatsHandler) []model.Org {
	role := currentRole(c)
	home := strings.TrimSpace(ctxString(c, "org_id"))
	var all []model.Org
	if h != nil && h.repo != nil {
		all, _ = repository.NewOrgRepo(h.repo.DB()).ListActive()
	}
	if role == model.RoleVisionAdmin || role == model.RoleCLevel {
		return all
	}
	var out []model.Org
	for _, o := range all {
		if o.OrgID == home {
			out = append(out, o)
		}
	}
	return out
}

func weeklySelectedOrg(c echo.Context, orgs []model.Org) (string, error) {
	want := strings.TrimSpace(c.QueryParam("org"))
	if want == "" {
		want = strings.TrimSpace(c.FormValue("org"))
	}
	if currentRole(c) == model.RoleVisionAdmin && (currentOrg(c) == repository.OrgAll) && want == "" {
		return "", nil
	}
	if want == "" {
		if len(orgs) == 1 {
			return orgs[0].OrgID, nil
		}
		cur := currentOrg(c)
		for _, o := range orgs {
			if o.OrgID == cur {
				return cur, nil
			}
		}
		if len(orgs) > 0 {
			return orgs[0].OrgID, nil
		}
		return "", fmt.Errorf("org")
	}
	for _, o := range orgs {
		if o.OrgID == want {
			return want, nil
		}
	}
	return "", fmt.Errorf("org")
}

func weeklyOrgWritable(c echo.Context, orgID string) bool {
	if currentRole(c) == model.RoleVisionAdmin {
		return orgID != "" && orgID != repository.OrgAll
	}
	return strings.TrimSpace(ctxString(c, "org_id")) == orgID
}

func weeklyCanExportAll(c echo.Context) bool {
	r := currentRole(c)
	return r == model.RoleVisionAdmin || r == model.RoleCLevel
}

func weeklyWriteTarget(c echo.Context) (time.Time, string, error) {
	week := parseWeekMonday(nz(c.FormValue("week"), c.QueryParam("week")), time.Now())
	orgID := strings.TrimSpace(nz(c.FormValue("org"), c.QueryParam("org")))
	if orgID == "" {
		id, err := resolveInsertOrg(c)
		if err != nil {
			return week, "", echo.ErrForbidden
		}
		orgID = id
	}
	if !weeklyOrgWritable(c, orgID) {
		return week, "", echo.ErrForbidden
	}
	return week, orgID, nil
}

func weeklyReportURL(week time.Time, orgID string, edit bool) string {
	u := "/stats/company-weekly?week=" + week.Format("2006-01-02") + "&org=" + orgID
	if edit {
		u += "&edit=1"
	}
	return u
}

func weeklyTabs(h *StatsHandler, orgs []model.Org, week time.Time) ([]weeklyReportTab, int, int) {
	var tabs []weeklyReportTab
	teams, cards := 0, 0
	for _, o := range orgs {
		v, err := buildWeeklyReportView(h.repo, o.OrgID, week, false)
		n := 0
		if err == nil {
			for _, c := range v.Cards {
				if c.HasContent {
					n++
				}
			}
		}
		tabs = append(tabs, weeklyReportTab{OrgID: o.OrgID, Name: o.NavLabel(), Count: n})
		if n > 0 {
			teams++
			cards += n
		}
	}
	return tabs, teams, cards
}

func keepManual(in []repository.CompanyWeeklyLine) []repository.CompanyWeeklyLine {
	var out []repository.CompanyWeeklyLine
	for _, l := range in {
		if l.Manual {
			out = append(out, l)
		}
	}
	return out
}

func linesFromEdit(raw, draft string) []repository.CompanyWeeklyLine {
	out, _ := applyEditedLines(raw, repository.SplitWeeklyLines(draft), nil, nil)
	return out
}

func applyEditedLines(raw string, auto []repository.CompanyWeeklyLine, oldHidden, restore []string) ([]repository.CompanyWeeklyLine, []string) {
	restoreSet := map[string]bool{}
	for _, k := range restore {
		if k = strings.TrimSpace(k); k != "" {
			restoreSet[k] = true
		}
	}
	// 95-218 ③: 비교는 정규화(번호·표식·전각 공백·연속 공백 제거) 후. 같은 구역의 정규화 동일 줄은 1줄만 쓴다.
	var texts []string
	seenText := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(line)
		t = strings.TrimPrefix(t, "·")
		t = strings.TrimPrefix(t, "*")
		t = strings.TrimPrefix(t, "+")
		t = strings.TrimSpace(t)
		n := repository.NormalizeWeeklyLine(t)
		if n == "" || seenText[n] {
			continue
		}
		seenText[n] = true
		texts = append(texts, t)
	}
	used := make([]bool, len(auto))
	var out []repository.CompanyWeeklyLine
	var leftover []string
	for _, t := range texts {
		hit := -1
		nt := repository.NormalizeWeeklyLine(t)
		for i, a := range auto {
			if used[i] {
				continue
			}
			if repository.NormalizeWeeklyLine(a.Text) == nt {
				hit = i
				break
			}
		}
		if hit >= 0 {
			used[hit] = true
			out = append(out, auto[hit])
			continue
		}
		leftover = append(leftover, t)
	}
	var leftoverAuto []repository.CompanyWeeklyLine
	for i, a := range auto {
		if !used[i] {
			leftoverAuto = append(leftoverAuto, a)
		}
	}
	if len(leftover) == 1 && len(leftoverAuto) == 1 {
		a := leftoverAuto[0]
		out = append(out, repository.CompanyWeeklyLine{Text: leftover[0], Manual: true, Key: a.Key})
		leftover, leftoverAuto = nil, nil
	} else {
		for _, t := range leftover {
			out = append(out, repository.CompanyWeeklyLine{Text: t, Manual: true})
		}
	}
	out = repository.DedupeWeeklyLines(out)
	hide := map[string]bool{}
	for _, k := range oldHidden {
		k = strings.TrimSpace(k)
		if k != "" && !restoreSet[k] {
			hide[k] = true
		}
	}
	for _, a := range leftoverAuto {
		k := a.Key
		if strings.TrimSpace(k) == "" {
			k = repository.WeeklyLineHashKey(a.Text)
		}
		if !restoreSet[k] {
			hide[k] = true
		}
	}
	var hidden []string
	for k := range hide {
		hidden = append(hidden, k)
	}
	sort.Strings(hidden)
	return out, hidden
}

// applyIfChanged 제출한 글이 화면에 그려진 줄과 정규화 후 같고 저장 줄도 이미 있으면 저장 줄을 그대로 둔다(changed=false).
func applyIfChanged(raw string, auto, saved []repository.CompanyWeeklyLine, hidden, restore []string) (lines []repository.CompanyWeeklyLine, hid []string, changed bool) {
	shown := repository.MergeWeeklyLinesKeyed(auto, saved, hidden)
	same := repository.SameWeeklyTexts(lineTexts(shown), rawLineTexts(raw))
	if same && len(saved) > 0 && len(restore) == 0 {
		// 옛 중복 저장 문서는 합쳐서 저장한다(이력에는 남기지 않는다). 중복이 없으면 저장 줄을 그대로 둔다.
		if dd := repository.DedupeWeeklyLines(saved); len(dd) != len(saved) {
			return dd, hidden, false
		}
		return saved, hidden, false
	}
	nl, nh := applyEditedLines(raw, auto, hidden, restore)
	return nl, nh, !same || len(restore) > 0
}

func lineTexts(in []repository.CompanyWeeklyLine) []string {
	var out []string
	for _, l := range in {
		out = append(out, l.Text)
	}
	return out
}

func rawLineTexts(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		out = append(out, line)
	}
	return out
}

func sameLineTexts(a, b []repository.CompanyWeeklyLine) bool {
	return repository.SameWeeklyTexts(lineTexts(a), lineTexts(b))
}

func lineChangeNote(c echo.Context, rowKey string) string {
	if c.FormValue("reaggregate") == "1" {
		return "다시 집계"
	}
	if c.FormValue("touch_"+rowKey) == "1" {
		return "줄 수정"
	}
	return ""
}

func extrasOnlyChanged(before string, doc repository.CompanyWeeklyDoc) bool {
	old := repository.ParseCompanyWeeklyDoc(before)
	if len(old.Rows) != len(doc.Rows) {
		return false
	}
	// 95-192: 팀 전체 금주·차주를 고치면 내용 변경이다(확정 보고서는 「작성 중」으로 돌아간다).
	if repository.JoinWeeklyLines(old.TeamDone) != repository.JoinWeeklyLines(doc.TeamDone) ||
		repository.JoinWeeklyLines(old.TeamPlan) != repository.JoinWeeklyLines(doc.TeamPlan) {
		return false
	}
	for k, n := range doc.Rows {
		o := old.Rows[k]
		if repository.JoinWeeklyLines(n.DoneLines) != nz(repository.JoinWeeklyLines(o.DoneLines), o.Prev) {
			return false
		}
		if repository.JoinWeeklyLines(n.PlanLines) != nz(repository.JoinWeeklyLines(o.PlanLines), o.Plan) {
			return false
		}
	}
	return true
}

func nz(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
