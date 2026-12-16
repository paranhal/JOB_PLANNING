package handler

import (
	"regexp"
	"fmt"
	"strings"
	"time"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

type weeklyReportKPI struct {
	Label  string
	Value  string
	Hint   string
	Mnt    bool
	Auto   bool
	Empty  bool
	Warn   bool
	Source string
	Items  []weeklyKPIItem // 95-246: 이 숫자에 데이터가 잡힌 사업(·활동) 목록. 박스를 누르면 펼친다.
}

// weeklyKPIItem KPI 박스를 펼쳤을 때 한 줄. Href 가 있으면 눌러서 들어간다(사업 화면 또는 이 화면의 카드).
type weeklyKPIItem struct {
	Name      string
	Count     int
	Href      string         // 사업(또는 활동 카드) 주소
	HrefLabel string         // 「사업 화면」 또는 「카드로 이동」
	Rows      []weeklyKPIRow // 95-246: 이 숫자를 이루는 개별 업무·방문·접수. 사업 이름을 누르면 펼쳐진다.
	CarryN    int            // 95-268: Rows 중 이월(지연) 줄 수. 통계 박스(전주 기준)와는 따로 센다.
}

// weeklyKPIRow KPI 목록 한 줄(개별 작업). Href 로 그 작업 화면에 들어간다.
type weeklyKPIRow struct {
	Date, Title, Assignee, Status, Href string
	No                                  int  // 사업별 작업 목록의 번호
	Carry                               bool // 95-268: 이월(지연) 줄
}

// isCarryLineText 「제목(N주 지연) N회(이월)」 형식의 이월 줄인지(weeklyCarryTitle 과 같은 형식).
func isCarryLineText(t string) bool {
	return strings.Contains(t, "주 지연)") || strings.Contains(t, "(이월)")
}

// statBoxRows 사업 카드의 통계 박스(key 목록)에서 개별 항목을 꺼낸다. doneOnly 면 완료 건만.
func statBoxRows(boxes []model.CompanyWeeklyStatBox, keys []string, doneOnly bool) []weeklyKPIRow {
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	var out []weeklyKPIRow
	for _, b := range boxes {
		if !want[b.Key] {
			continue
		}
		for _, it := range b.Items {
			if doneOnly && !it.Done {
				continue
			}
			title := strings.TrimSpace(it.Title)
			if s := strings.TrimSpace(it.Site); s != "" && s != title {
				if title == "" {
					title = s
				} else {
					title = s + " · " + title
				}
			}
			out = append(out, weeklyKPIRow{Date: it.Date, Title: title, Assignee: it.Assignee, Status: it.Status, Href: it.Href})
		}
	}
	return out
}

type weeklyReportCard struct {
	RowKey       string
	No           int
	Title        string
	Customer     string
	Assignee     string
	Kind         string
	KindLabel    string
	Support      bool
	Missing      bool
	Done         []repository.CompanyWeeklyLine
	Plan         []repository.CompanyWeeklyLine
	Need         string
	Decision     string
	HasContent   bool
	Edit         bool
	HiddenN      int
	HiddenKeys   []string
	StatBoxes    []model.CompanyWeeklyStatBox
	ProjectID    string
	ProjectNo    string            // 95-270 5-3: 이름이 겹치는 사업 행에만 채우는 사업 번호(작은 글씨)
	LineLinks    map[string]string // 줄 Key(task:ID) → 업무·점검 방문·AS 열기 주소 (95-227)
	ProgressLine string
	// 95-181 「금주에 넣기」·「차주에 넣기」 줄(줄바꿈으로 이은 문자열). 구조가 없으면 비어 있다.
	InputDone, InputNext string
	// 하부 업무 배지가 붙은 사이트 수 요약(95-179D)
	Badges []repository.BadgeCount
}

type weeklyReportTab struct {
	OrgID string
	Name  string
	Count int
}

type weeklyReportView struct {
	NoChange     bool               // 95-218: 저장했지만 수정한 내용이 없어 쓰지 않았다
	LinkedTasks  []weeklyLinkedTask // 95-197
	Week         time.Time
	WeekInfo     model.WeekInfo
	Anchor       time.Time
	OrgID        string
	OrgName      string
	OrgShort     string
	OrgNote      string
	Status       string
	HasReport    bool
	CanEdit      bool
	CanConfirm   bool
	NeedOrg      bool
	MissingN     int
	Tabs         []weeklyReportTab
	VisibleTeams int
	VisibleCards int
	KPI          []weeklyReportKPI
	Cards        []weeklyReportCard
	Progress     *repository.CompanyWeeklyProgress
	// 95-192: 팀 전체 금주 추진내역·차주 추진계획
	TeamDone, TeamPlan []repository.CompanyWeeklyLine
	// 95-228: 문서에 기록된 실적 시작일이 현재 선택과 다르면 true. 사업 행 저장분은 병합하지 않고 안내만 띄운다.
	ActualStale                bool
	ActualStaleLabel           string
	TeamDoneText, TeamPlanText string
	ProgressMode               string
	ProgressCycle              string
	ProgressFromPrev           bool
	ProgressDone               string
	ProgressTotal              string
	ProgressPct                string
	ProgressMemo               string
	ProgressCycleSel           string
	NeedSalesRow               bool
	Draft                      model.CompanyWeeklyDraft
	WeeklyDebug                bool
	Close                      weeklyCloseView // 95-212
}

// weeklyNow 시험에서 가짜 시계를 꽂는 자리.
var weeklyNow = time.Now

// weeklyCloseView 95-212: 주 1차 마감 표시. State 가 비면 표시하지 않는다.
type weeklyCloseView struct {
	State     string // "" | "pending"(마감 전) | "closed"(마감됨)
	Label     string // 11/13(금) 24:00
	AtMs      int64  // 마감 시각(ms) — 화면 카운트다운용
	NowMs     int64  // 서버 현재 시각(ms) — 브라우저 시계와 무관하게 서버 기준
	Remaining string // 남은 시간 문구(서버 계산)
	Banner    bool   // 마감 5분 전 안내 띠 대상(쓰기 권한 + 마감 전)
}

func buildWeeklyClose(weekMon time.Time, doc repository.CompanyWeeklyDoc, canEdit bool, now time.Time) weeklyCloseView {
	now = now.In(model.KST())
	closeAt := repository.WeeklyCloseTime(weekMon)
	v := weeklyCloseView{Label: repository.WeeklyCloseLabel(weekMon), AtMs: closeAt.UnixMilli(), NowMs: now.UnixMilli()}
	thisWeek := repository.WeekInfoOf(now).Monday.Equal(repository.WeekInfoOf(weekMon).Monday)
	switch {
	case doc.Close1At() != "":
		v.State = "closed"
	case thisWeek && now.Before(closeAt):
		v.State = "pending"
		d := closeAt.Sub(now)
		switch {
		case d >= 24*time.Hour:
			v.Remaining = fmt.Sprintf("%d일 %d시간", int(d.Hours())/24, int(d.Hours())%24)
		case d >= time.Hour:
			v.Remaining = fmt.Sprintf("%d시간 %d분", int(d.Hours()), int(d.Minutes())%60)
		default:
			v.Remaining = fmt.Sprintf("%d분", int(d.Minutes())+1)
		}
		v.Banner = canEdit
	case thisWeek:
		v.State = "closed" // 마감 시각은 지났고 아직 기록 전(스케줄러 직전)
	}
	return v
}

// companyWeeklyAnchor 95-227: 화면에서 고르는 값은 회의일(월요일)이다. 저장 키(week_anchor)도 같은 날짜.
// 실적 기간은 그 전주 월~일(ReportPeriodFor).
func companyWeeklyAnchor(meetingMon time.Time) time.Time {
	return repository.WeekInfoOf(meetingMon).Monday
}

func parseWeekMonday(s string, now time.Time) time.Time {
	loc := now.Location()
	if t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(s), loc); err == nil {
		return repository.WeekInfoOf(t).Monday
	}
	// 95-227: 기본 선택 = 다가오는 회의일(월). 금요일 11/27 → 11/30, 회의 당일 월요일 11/30 → 11/30.
	return repository.WeekInfoOf(reportMeetingMonday(now)).Monday
}

func buildWeeklyReportView(repo *repository.StatsRepo, orgID string, weekMon time.Time, canEdit bool) (weeklyReportView, error) {
	// 95-227: weekMon 은 회의일(월). 실적 주 = 그 전주(actualMon). 마감·정기점검 누적·내보내기 제목은 실적 주 기준.
	meetMon := repository.WeekInfoOf(weekMon).Monday
	anchor := companyWeeklyAnchor(meetMon)
	actualMon := meetMon.AddDate(0, 0, -7)
	wi := repository.WeekInfoOf(actualMon)
	weekMon = meetMon
	v := weeklyReportView{
		Week: meetMon, WeekInfo: wi, Anchor: anchor, OrgID: orgID,
		CanEdit: canEdit, CanConfirm: canEdit,
		ProgressMode:  repository.WeeklyProgressModeManual,
		ProgressCycle: "반기",
	}
	if repo == nil {
		return v, fmt.Errorf("repo")
	}
	short, name := repo.OrgShortAndName(orgID)
	v.OrgShort, v.OrgName = short, name
	v.ProgressMode = repo.WeeklyProgressMode(orgID)
	v.ProgressCycle = repo.WeeklyProgressCycle(orgID)

	draft, err := repo.BuildCompanyWeeklyDraftOrg(anchor, orgID)
	if err != nil {
		return v, err
	}
	savedRep, _ := repo.GetCompanyWeeklyReport(orgID, draft.Period.Anchor)
	doc := repository.ParseCompanyWeeklyDoc(savedRep.ContentJSON)
	if savedRep.ReportID != "" && !doc.ActualMatches(draft.Period.PrevFrom) {
		v.ActualStale = true
		v.ActualStaleLabel = weeklyActualRangeLabel(doc.ActualFrom)
	}
	if savedRep.ReportID != "" {
		v.HasReport = true
		v.Status = savedRep.Status
		if !v.ActualStale {
			draft.Rows = repository.ApplyCompanyWeeklySaved(draft.Rows, doc.Rows)
		}
	} else {
		v.Status = repository.CompanyWeeklyStatusDraft
	}
	v.Draft = draft
	v.Close = buildWeeklyClose(actualMon, doc, canEdit, weeklyNow())
	v.Progress = doc.Progress
	v.TeamDone, v.TeamPlan = doc.TeamDone, doc.TeamPlan
	v.TeamDoneText = repository.JoinWeeklyLines(doc.TeamDone)
	v.TeamPlanText = repository.JoinWeeklyLines(doc.TeamPlan)
	v.ProgressCycleSel = v.ProgressCycle
	if v.Progress == nil || progressEmpty(v.Progress) {
		prevAnchor := draft.Period.Anchor
		if t, err := time.ParseInLocation("2006-01-02", draft.Period.Anchor, weekMon.Location()); err == nil {
			prev, _ := repo.GetCompanyWeeklyReport(orgID, t.AddDate(0, 0, -7).Format("2006-01-02"))
			prevDoc := repository.ParseCompanyWeeklyDoc(prev.ContentJSON)
			if prevDoc.Progress != nil && !progressEmpty(prevDoc.Progress) {
				cp := *prevDoc.Progress
				cp.UpdatedBy, cp.UpdatedAt, cp.Log = "", "", nil
				v.Progress = &cp
				v.ProgressFromPrev = savedRep.ReportID == "" || progressEmpty(doc.Progress)
				_ = prevAnchor
			}
		}
	}

	// 95-250: 업무 회의와 같은 공용 집계(CollectWeeklyFacts)를 쓴다. 구간은 실적 시작~집계 종료일.
	facts, err := repo.CollectWeeklyFacts(orgID, draft.Period.PrevFrom, draft.Period.EffectiveTo)
	if draft.Period.Future {
		facts, err = repository.WeeklyFacts{}, nil
	}
	if err != nil {
		return v, err
	}
	statItems := facts.Items
	statByRow := repository.GroupCompanyWeeklyStatBoxes(draft.Rows, statItems)

	var cards []weeklyReportCard
	mntDone, asDone := 0, 0
	kpiSeenProject := map[string]bool{}
	var mntItems, asItems, projItems, actItems []weeklyKPIItem
	projSeen := map[string]bool{}
	projN, actN := 0, 0
	hasTech := false
	var projNames []string
	actKinds := map[string]int{}
	projNoShow := weeklySimilarProjectRows(draft.Rows) // 95-270 5-3: 이름이 겹치는 사업 행은 사업 번호를 작게 붙여 구분한다
	for _, row := range draft.Rows {
		saved := doc.Rows[row.RowKey]
		if v.ActualStale {
			saved = repository.CompanyWeeklySavedRow{} // 95-228: 다른 실적 주용 저장 줄은 병합하지 않는다
		}
		autoDone := repository.AutoToLines(row.AutoDone)
		if len(autoDone) == 0 {
			autoDone = repository.SplitWeeklyLinesKeyed(row.PrevText)
		}
		autoPlan := repository.AutoToLines(row.AutoPlan)
		if len(autoPlan) == 0 {
			autoPlan = repository.SplitWeeklyLinesKeyed(row.PlanText)
		}
		done := repository.MergeWeeklyLinesKeyed(autoDone, saved.DoneLines, saved.HiddenDone)
		plan := repository.MergeWeeklyLinesKeyed(autoPlan, saved.PlanLines, saved.HiddenPlan)
		if row.ActivityKind == "tech" {
			hasTech = true
		}
		need := strings.TrimSpace(saved.SupportNeeds)
		if need == "" {
			need = strings.TrimSpace(saved.Help)
		}
		if need == "" {
			need = row.HelpText
		}
		dec := strings.TrimSpace(saved.Decision)
		if dec == "" {
			dec = row.DecisionText
		}
		cust := strings.TrimSpace(saved.Customer)
		card := weeklyReportCard{
			RowKey: row.RowKey, Title: row.DisplayName, Customer: cust, Assignee: saved.Assignee,
			Kind: row.RowKind, Missing: row.MissingProject, ProjectID: row.ProjectID,
			ProjectNo: projNoShow[row.RowKey],
			Done: done, Plan: plan, Need: need, Decision: dec,
			StatBoxes: statByRow[row.RowKey],
		}
		if row.RowKind == "activity" {
			card.KindLabel = activityBadge(row.ActivityKind, row.DisplayName)
			actN++
			actKinds[card.KindLabel]++
		} else {
			if (hasLineText(done) || hasLineText(plan)) && (strings.TrimSpace(row.ProjectID) == "" || !projSeen[strings.TrimSpace(row.ProjectID)]) {
				projSeen[strings.TrimSpace(row.ProjectID)] = true
				projN++
				// 95-268: 건수는 항상 행 수와 같다. 통계 박스가 비면 보고서 줄(전주 추진·차주 계획·이월)에서 행을 만든다.
				pRows := statBoxRows(card.StatBoxes, []string{"mnt", "as", "work", "admin", "sales"}, false)
				if len(pRows) == 0 {
					pRows = lineRows(done, "전주 추진", plan, "차주 계획")
				}
				pCount := len(pRows)
				carryN := 0
				for _, r := range pRows {
					if r.Carry {
						carryN++
					}
				}
				projItems = append(projItems, weeklyKPIItem{Name: row.DisplayName, Count: pCount, CarryN: carryN, Href: weeklyProjectHref(strings.TrimSpace(row.ProjectID)), HrefLabel: "사업 화면", Rows: pRows})
				if len(projNames) < 3 {
					projNames = append(projNames, row.DisplayName)
				}
			}
		}
		card.HasContent = hasLineText(done) || hasLineText(plan) || need != "" || dec != ""
		// 95-197: 값이 없는 활동 블록은 보이지 않는다(사업 행은 그대로).
		if row.RowKind == "activity" && !card.HasContent {
			actN--
			actKinds[card.KindLabel]--
			continue
		}
		if row.RowKind == "activity" {
			aRows := lineRows(done, "전주 완료", plan, "금주 계획")
			actItems = append(actItems, weeklyKPIItem{Name: row.DisplayName, Count: len(aRows), Href: "#wc-" + row.RowKey, HrefLabel: "카드로 이동", Rows: aRows})
		}
		card.HiddenN = len(saved.HiddenDone) + len(saved.HiddenPlan)
		card.HiddenKeys = append(append([]string{}, saved.HiddenDone...), saved.HiddenPlan...)
		if row.MissingProject {
			v.MissingN++
		}
		// 95-227: 같은 사업이 보고서에 두 행으로 있으면 건수를 한 번만 센다(카드는 그대로 두 장).
		if pid := strings.TrimSpace(row.ProjectID); pid == "" || !kpiSeenProject[pid] {
			if pid != "" {
				kpiSeenProject[pid] = true
			}
			mntDone += row.MntDoneSites
			asDone += row.ASDoneCount
			if row.MntDoneSites > 0 {
				mntItems = append(mntItems, weeklyKPIItem{Name: row.DisplayName, Count: row.MntDoneSites, Href: weeklyProjectHref(pid), HrefLabel: "사업 화면",
					Rows: statBoxRows(card.StatBoxes, []string{"mnt"}, true)})
			}
			if row.ASDoneCount > 0 {
				asItems = append(asItems, weeklyKPIItem{Name: row.DisplayName, Count: row.ASDoneCount, Href: weeklyProjectHref(pid), HrefLabel: "사업 화면",
					Rows: statBoxRows(card.StatBoxes, []string{"as"}, true)})
			}
		}
		cards = append(cards, card)
	}
	// 95-197: 사업 블록을 먼저, 활동 블록은 그 뒤에 둔다(각자 원래 순서 유지).
	ordered := make([]weeklyReportCard, 0, len(cards))
	for _, c := range cards {
		if c.Kind != "activity" {
			ordered = append(ordered, c)
		}
	}
	for _, c := range cards {
		if c.Kind == "activity" {
			ordered = append(ordered, c)
		}
	}
	cards = ordered
	for i := range cards {
		cards[i].No = i + 1
		for _, l := range cards[i].Done {
			v.addLinkedTask(cards[i], l, "전주 완료")
		}
		for _, l := range cards[i].Plan {
			v.addLinkedTask(cards[i], l, "금주 계획")
		}
	}
	// 95-227: 보고서 줄·연결된 업무에서 원본(점검 방문·AS·업무)으로 들어가는 링크.
	var linkIDs []string
	for i := range cards {
		for _, ls := range [][]repository.CompanyWeeklyLine{cards[i].Done, cards[i].Plan} {
			for _, l := range ls {
				if id := strings.TrimPrefix(strings.TrimSpace(l.Key), "task:"); id != strings.TrimSpace(l.Key) && id != "" && id != "_" {
					linkIDs = append(linkIDs, id)
				}
			}
		}
	}
	if links, err := repo.WeeklyTaskLinks(linkIDs, orgID); err == nil && len(links) > 0 {
		for i := range cards {
			cards[i].LineLinks = map[string]string{}
			for _, ls := range [][]repository.CompanyWeeklyLine{cards[i].Done, cards[i].Plan} {
				for _, l := range ls {
					id := strings.TrimPrefix(strings.TrimSpace(l.Key), "task:")
					if h := links[id]; h != "" && id != strings.TrimSpace(l.Key) {
						cards[i].LineLinks[l.Key] = h
					}
				}
			}
		}
		for i := range v.LinkedTasks {
			v.LinkedTasks[i].Href = links[v.LinkedTasks[i].ID]
		}
		for _, list := range [][]weeklyKPIItem{actItems, projItems} {
			for i := range list {
				for j := range list[i].Rows {
					if k := strings.TrimPrefix(list[i].Rows[j].Href, "key:"); k != list[i].Rows[j].Href {
						id := strings.TrimPrefix(k, "task:")
						list[i].Rows[j].Href = ""
						if id != k {
							list[i].Rows[j].Href = links[id]
						}
					}
				}
			}
		}
	}
	for _, list := range [][]weeklyKPIItem{actItems, projItems} { // 업무 줄이 아니거나 주소를 못 구한 줄은 링크 없이 둔다
		for i := range list {
			for j := range list[i].Rows {
				if strings.HasPrefix(list[i].Rows[j].Href, "key:") {
					list[i].Rows[j].Href = ""
				}
			}
		}
	}
	v.Cards = cards
	v.NeedSalesRow = !hasTech

	mntHint, mntEmpty, mntWarn, src := weeklyProgressHint(repo, orgID, actualMon, v.ProgressMode, v.ProgressCycle, v.Progress, mntDone)
	v.KPI = []weeklyReportKPI{
		{Label: "정기점검", Value: fmt.Sprintf("%d건", mntDone), Hint: mntHint, Mnt: true, Auto: v.ProgressMode == repository.WeeklyProgressModeAuto, Empty: mntEmpty, Warn: mntWarn, Source: src, Items: mntItems},
		{Label: "A/S 처리", Value: fmt.Sprintf("%d건", asDone), Hint: asHint(asDone, projN), Items: asItems},
		{Label: "사업 업무", Value: fmt.Sprintf("%d개 사업", projN), Hint: strings.Join(projNames, " · "), Items: projItems},
		{Label: "영업·지원", Value: fmt.Sprintf("%d건", actN), Hint: actHint(actKinds), Items: actItems},
	}
	for i := range v.KPI {
		for j := range v.KPI[i].Items {
			for k := range v.KPI[i].Items[j].Rows {
				v.KPI[i].Items[j].Rows[k].No = k + 1 // 사업별 작업 목록 번호
			}
		}
	}
	if v.KPI[2].Hint == "" {
		v.KPI[2].Hint = "—"
	}
	if v.KPI[1].Hint == "" {
		v.KPI[1].Hint = "—"
	}
	if v.KPI[3].Hint == "" {
		v.KPI[3].Hint = "—"
	}
	fillProgressForm(&v)
	return v, nil
}

func fillProgressForm(v *weeklyReportView) {
	v.ProgressCycleSel = v.ProgressCycle
	if v.Progress == nil {
		return
	}
	if v.Progress.Cycle != "" {
		v.ProgressCycleSel = v.Progress.Cycle
	}
	if v.Progress.Done != nil {
		v.ProgressDone = fmt.Sprintf("%d", *v.Progress.Done)
	}
	if v.Progress.Total != nil {
		v.ProgressTotal = fmt.Sprintf("%d", *v.Progress.Total)
	}
	if v.Progress.Pct != nil {
		v.ProgressPct = formatViewPct(*v.Progress.Pct)
	}
	v.ProgressMemo = v.Progress.Memo
}

func progressEmpty(p *repository.CompanyWeeklyProgress) bool {
	if p == nil {
		return true
	}
	return p.Done == nil && p.Total == nil && p.Pct == nil && strings.TrimSpace(p.Memo) == ""
}

func hasLineText(lines []repository.CompanyWeeklyLine) bool {
	for _, l := range lines {
		if strings.TrimSpace(l.Text) != "" {
			return true
		}
	}
	return false
}

func activityBadge(kind, name string) string {
	switch kind {
	case "tech":
		return "영업"
	case "unlinked":
		if strings.TrimSpace(name) != "" {
			return name
		}
		return "미연결"
	case "asset":
		return "지원"
	case "mnt_as":
		return "지원"
	}
	if strings.Contains(name, "영업") {
		return "영업"
	}
	if strings.Contains(name, "타팀") || strings.Contains(name, "타 팀") {
		return "타팀 지원"
	}
	return "지원"
}

func asHint(as, projects int) string {
	if as == 0 {
		return "—"
	}
	if projects > 0 {
		return fmt.Sprintf("%d개 유지관리 사업 합계", projects)
	}
	return "완료 AS"
}

func actHint(m map[string]int) string {
	var parts []string
	for _, k := range []string{"영업", "지원", "타팀 지원", "미연결"} {
		if m[k] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d건", k, m[k]))
		}
	}
	return strings.Join(parts, " · ")
}

func weeklyProgressHint(repo *repository.StatsRepo, orgID string, weekMon time.Time, mode, cycle string, saved *repository.CompanyWeeklyProgress, weekDone int) (hint string, empty bool, warn bool, src string) {
	if mode == repository.WeeklyProgressModeAuto {
		src = "자동 집계"
		quota, cum, month, err := repo.CompanyMntMonthProgress(orgID, weekMon)
		if err != nil {
			return "—", true, false, src
		}
		if quota <= 0 {
			if weekDone == 0 {
				return "해당 없음", true, false, src
			}
			return "—", true, false, src
		}
		pct := repository.ProgressPct(cum, quota)
		return fmt.Sprintf("%d월 · 누적 %d/%d건 · 달성률 %s%%", month, cum, quota, formatViewPct(pct)), false, cum > quota, src
	}
	src = "작성자 입력"
	if saved == nil {
		return "진행율 미입력", true, false, src
	}
	label, emp, w := saved.Display(cycle)
	return label, emp, w, src
}

func formatViewPct(v float64) string {
	s := fmt.Sprintf("%.1f", v)
	return strings.TrimSuffix(s, ".0")
}

// weeklyLinkedTask 95-197: 보고서 블록(사업·활동)에 연결된 일반 업무 한 건. 연결 변경 목록에 쓴다.
type weeklyLinkedTask struct {
	ID, Title, Block, Bucket string
	Href                     string // 업무·점검 방문·AS 열기 주소
	Activity                 bool
}

func (v *weeklyReportView) addLinkedTask(c weeklyReportCard, l repository.CompanyWeeklyLine, bucket string) {
	id := strings.TrimPrefix(strings.TrimSpace(l.Key), "task:")
	if id == strings.TrimSpace(l.Key) || id == "" || id == "_" {
		return
	}
	for _, t := range v.LinkedTasks {
		if t.ID == id {
			return
		}
	}
	v.LinkedTasks = append(v.LinkedTasks, weeklyLinkedTask{
		ID: id, Title: l.Text, Block: c.Title, Bucket: bucket, Activity: c.Kind == "activity",
	})
}

// weeklyProjectHref 사업 화면 주소. 사업이 없으면 빈 값.
func weeklyProjectHref(projectID string) string {
	id := strings.TrimSpace(projectID)
	if id == "" {
		return ""
	}
	return "/projects/" + id
}

// lineRows 활동 카드의 줄(전주 완료·금주 계획)을 KPI 목록 줄로 바꾼다. 업무 줄은 나중에 LineLinks 로 주소를 붙인다.
func lineRows(done []repository.CompanyWeeklyLine, doneLabel string, plan []repository.CompanyWeeklyLine, planLabel string) []weeklyKPIRow {
	var out []weeklyKPIRow
	for _, l := range done {
		if strings.TrimSpace(l.Text) != "" {
			out = append(out, weeklyKPIRow{Title: l.Text, Status: doneLabel, Href: "key:" + l.Key})
		}
	}
	for _, l := range plan {
		if strings.TrimSpace(l.Text) != "" {
			r := weeklyKPIRow{Title: l.Text, Status: planLabel, Href: "key:" + l.Key}
			if isCarryLineText(l.Text) {
				r.Carry, r.Status = true, "이월 지연"
			}
			out = append(out, r)
		}
	}
	return out
}

// weeklyActualRangeLabel 95-228: 실적 시작일(YYYY-MM-DD) → "11.16~11.22" 안내용 구간.
func weeklyActualRangeLabel(from string) string {
	t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(from), time.Local)
	if err != nil {
		return from
	}
	return t.Format("01.02") + "~" + t.AddDate(0, 0, 6).Format("01.02")
}


var weeklyNameStrip = regexp.MustCompile(`\([^)]*\)|\s+|공주시|충청남도|충남`)

// weeklySimilarProjectRows 95-270 5-3: 사업 행 중 이름이 서로 같거나 한쪽이 다른 쪽을 포함하는(예: 1차·2차) 행의 키 → 사업 번호.
func weeklySimilarProjectRows(rows []model.CompanyWeeklyRow) map[string]string {
	type it struct{ key, pid, base string }
	var ps []it
	for _, r := range rows {
		if r.RowKind != "project" || strings.TrimSpace(r.ProjectID) == "" {
			continue
		}
		ps = append(ps, it{r.RowKey, strings.TrimSpace(r.ProjectID), weeklyNameStrip.ReplaceAllString(r.DisplayName, "")})
	}
	out := map[string]string{}
	for i := range ps {
		for j := range ps {
			if i == j || ps[i].pid == ps[j].pid || len([]rune(ps[i].base)) < 6 || len([]rune(ps[j].base)) < 6 {
				continue
			}
			if strings.Contains(ps[i].base, ps[j].base) || strings.Contains(ps[j].base, ps[i].base) {
				out[ps[i].key] = ps[i].pid
			}
		}
	}
	return out
}
