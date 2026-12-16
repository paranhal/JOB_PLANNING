package repository

import (
	"strconv"
	"strings"

	"customer-support/internal/model"
)

func (r *StatsRepo) composeActivityTexts(row weeklyReportRow, p model.CompanyWeeklyPeriod, mapped map[string]bool, orgID string, unassigned []model.CompanyWeeklyUnassigned) (prev, plan string, autoDone, autoPlan []model.CompanyWeeklyAutoLine, err error) {
	kind := activityKindOf(row)
	exclProjects, _ := mappedExcludeSQL(mapped)
	var prevLines, planLines []keyedLine
	switch kind {
	case "unlinked":
		autoDone, autoPlan = composeUnlinkedFromUnassigned(unassigned)
		return joinAutoLines(autoDone), joinAutoLines(autoPlan), autoDone, autoPlan, nil
	case "asset":
		prevLines, err = r.listAssetActivityLines(p.PrevFrom, p.PrevToEx, true, exclProjects, orgID)
		if err != nil {
			return "", "", nil, nil, err
		}
		planLines, err = r.listAssetActivityLines(p.ThisFrom, p.ThisToEx, false, exclProjects, orgID)
	case "tech":
		prevLines, err = r.listTechSalesActivityLines(p.PrevFrom, p.PrevToEx, orgID, false)
		if err != nil {
			return "", "", nil, nil, err
		}
		planLines, err = r.listTechSalesActivityLines(p.ThisFrom, p.ThisToEx, orgID, true)
	case "mnt_as":
		prev, plan, err = r.composeUnmappedMntASTexts(p, mapped, orgID)
		return prev, plan, splitAuto(prev, "agg:mntas:done"), splitAuto(plan, "agg:mntas:plan"), err
	default:
		if !model.IsWeeklyActivityKind(kind) {
			return "", "", nil, nil, nil
		}
	}
	if err != nil {
		return "", "", nil, nil, err
	}
	// 95-197: 업무에 직접 붙인 활동 분류 업무를 같은 블록에 모은다.
	tagDone, err := r.listTaggedActivityTaskLines(kind, p, orgID, true)
	if err != nil {
		return "", "", nil, nil, err
	}
	tagPlan, err := r.listTaggedActivityTaskLines(kind, p, orgID, false)
	if err != nil {
		return "", "", nil, nil, err
	}
	prevLines = appendTaggedLines(prevLines, tagDone)
	progLines, err := r.listActivityProgressLines(kind, p, orgID, exclProjects)
	if err != nil {
		return "", "", nil, nil, err
	}
	prevLines = appendTaggedLines(prevLines, progLines) // 95-212: 금주 「진행 중」
	planLines = appendTaggedLines(planLines, tagPlan)
	autoDone = keyedToAuto(prevLines)
	autoPlan = keyedToAuto(planLines)
	return joinAutoLines(autoDone), joinAutoLines(autoPlan), autoDone, autoPlan, nil
}

type keyedLine struct {
	Key, Text string
}

func keyedToAuto(in []keyedLine) []model.CompanyWeeklyAutoLine {
	var out []model.CompanyWeeklyAutoLine
	seen := map[string]bool{}
	for _, s := range in {
		t := strings.TrimSpace(s.Text)
		if t == "" || seen[s.Key+t] {
			continue
		}
		seen[s.Key+t] = true
		out = append(out, model.CompanyWeeklyAutoLine{Key: s.Key, Text: t})
	}
	return dedupeAutoLines(out) // 95-205: 문구가 완전히 같은 자동 줄은 1줄
}

func splitAuto(text, prefix string) []model.CompanyWeeklyAutoLine {
	var out []model.CompanyWeeklyAutoLine
	for i, l := range SplitWeeklyLines(text) {
		out = append(out, model.CompanyWeeklyAutoLine{Key: prefix + ":" + strconv.Itoa(i), Text: l.Text})
	}
	return out
}

func activityKindOf(row weeklyReportRow) string {
	if row.Kind != "activity" {
		return ""
	}
	k := strings.TrimSpace(row.ActivityKind)
	if k == "mnt_as" || k == "unlinked" || model.IsWeeklyActivityKind(k) {
		return k
	}
	return ""
}

func composeUnlinkedFromUnassigned(items []model.CompanyWeeklyUnassigned) (autoDone, autoPlan []model.CompanyWeeklyAutoLine) {
	var prevItems, planItems []model.CompanyWeeklyUnassigned
	for _, it := range items {
		if it.Reason != model.UnassignedReasonNoProject {
			continue
		}
		if it.Bucket == "prev" {
			prevItems = append(prevItems, it)
			continue
		}
		planItems = append(planItems, it)
	}
	return collapseUnlinkedLines(prevItems), collapseUnlinkedLines(planItems)
}

func unlinkedAutoKey(it model.CompanyWeeklyUnassigned) string {
	switch it.Kind {
	case model.ScopeWorkAS:
		return "as:" + it.ID
	case model.ScopeWorkMaintenance:
		return "mnt:" + it.ID
	default:
		return "task:" + it.ID
	}
}

// unlinkedLineTitle 95-270 5-2: 업무명 — 내용 요약. 합침 키도 이 문구이므로 내용이 다르면 별도 줄이다.
func unlinkedLineTitle(it model.CompanyWeeklyUnassigned) string {
	return weeklyLineText(it.Title, it.Summary)
}

func collapseUnlinkedLines(items []model.CompanyWeeklyUnassigned) []model.CompanyWeeklyAutoLine {
	type grp struct {
		first model.CompanyWeeklyUnassigned
		n     int
	}
	order := []string{}
	bag := map[string]*grp{}
	for _, it := range items {
		key := it.KindLabel + "\n" + unlinkedLineTitle(it)
		g, ok := bag[key]
		if !ok {
			g = &grp{first: it}
			bag[key] = g
			order = append(order, key)
		}
		g.n++
	}
	var out []model.CompanyWeeklyAutoLine
	for _, key := range order {
		g := bag[key]
		text := "[" + g.first.KindLabel + "] " + unlinkedLineTitle(g.first)
		if g.n > 1 {
			text += " ×" + strconv.Itoa(g.n)
		}
		out = append(out, model.CompanyWeeklyAutoLine{Key: unlinkedAutoKey(g.first), Text: text})
	}
	return out
}

func mappedExcludeSQL(mapped map[string]bool) (projects, sales string) {
	var pids []string
	for id := range mapped {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		pids = append(pids, strings.ReplaceAll(id, "'", "''"))
	}
	if len(pids) == 0 {
		return "'__none__'", "'__none__'"
	}
	in := "'" + strings.Join(pids, "','") + "'"
	return in, in
}

func bulletLines(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		if !strings.HasPrefix(s, "·") {
			s = "·" + s
		}
		out = append(out, s)
	}
	return out
}

func (r *StatsRepo) listAssetActivityLines(from, toEx string, done bool, exclProjects, orgID string) ([]keyedLine, error) {
	dateSQL := `COALESCE(NULLIF(TRIM(t.complete_date),''), NULLIF(TRIM(t.work_date),''), NULLIF(TRIM(t.due_date),''))`
	statusSQL := `t.status='complete'`
	if !done {
		statusSQL = `t.status NOT IN ('complete','cancelled')`
		dateSQL = `COALESCE(NULLIF(TRIM(t.due_date),''), NULLIF(TRIM(t.work_date),''))`
	}
	orgSQL, orgArgs, err := AppendOrgSQL("t", orgID)
	if err != nil {
		return nil, err
	}
	q := `
		SELECT t.task_id, t.title
		FROM work_tasks t
		WHERE ` + statusSQL + `
		  AND TRIM(COALESCE(` + dateSQL + `,'')) != ''
		  AND ` + dateSQL + ` >= ? AND ` + dateSQL + ` < ?
		  AND TRIM(COALESCE(t.project_id,'')) NOT IN (` + exclProjects + `)
		  AND (
		        t.title LIKE '%설치%' OR t.title LIKE '%회수%' OR t.title LIKE '%이동%'
		     OR EXISTS (SELECT 1 FROM work_task_assets wta WHERE wta.task_id=t.task_id)
		  )` + orgSQL + `
		ORDER BY ` + dateSQL + `, t.title`
	args := append([]interface{}{from, toEx}, orgArgs...)
	rows, err := r.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []keyedLine
	for rows.Next() {
		var id, title string
		if err := rows.Scan(&id, &title); err != nil {
			return nil, err
		}
		out = append(out, keyedLine{Key: lineKey("task", id), Text: title})
	}
	return out, rows.Err()
}

func (r *StatsRepo) listTechSalesActivityLines(from, toEx, orgID string, plan bool) ([]keyedLine, error) {
	orgSQL, orgArgs, err := AppendOrgSQL("sp", orgID)
	if err != nil {
		return nil, err
	}
	qorgSQL, qorgArgs, err := AppendOrgSQL("q", orgID)
	if err != nil {
		return nil, err
	}
	datePred := `a.activity_date >= ? AND a.activity_date < ?`
	args := []interface{}{from, toEx}
	if plan {
		datePred = `((a.activity_date >= ? AND a.activity_date < ?) OR (TRIM(COALESCE(a.next_action_date,'')) != '' AND a.next_action_date >= ? AND a.next_action_date < ?))`
		args = []interface{}{from, toEx, from, toEx}
	}
	var out []keyedLine
	arows, err := r.db.Query(`
		SELECT a.activity_id,
		       COALESCE(NULLIF(TRIM(wp.name),''), NULLIF(TRIM(sp.name),''), ''),
		       COALESCE(NULLIF(TRIM(a.title),''), a.activity_type)
		FROM sales_activities a
		LEFT JOIN work_projects wp ON wp.sales_project_id = a.sales_id
		LEFT JOIN sales_projects sp ON sp.sales_id = a.sales_id
		WHERE `+datePred+`
		  AND a.activity_type IN ('research','proposal','quote','rfp','bid','requirement','material','rfp_received')`+orgSQL+`
		ORDER BY a.activity_date, a.title`, append(args, orgArgs...)...)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for arows.Next() {
		var id, pname, title string
		if err := arows.Scan(&id, &pname, &title); err != nil {
			arows.Close()
			return nil, err
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, keyedLine{Key: lineKey("sales", id), Text: prefixBiz(pname, title)})
	}
	arows.Close()

	qrows, err := r.db.Query(`
		SELECT q.quote_id,
		       COALESCE(NULLIF(TRIM(wp.name),''), ''),
		       COALESCE(NULLIF(TRIM(q.title),''), q.quote_no)
		FROM sales_quotes q
		LEFT JOIN work_projects wp ON wp.sales_project_id = q.sales_id
		WHERE q.quote_date >= ? AND q.quote_date < ?`+qorgSQL+`
		ORDER BY q.quote_date, q.quote_no`, append([]interface{}{from, toEx}, qorgArgs...)...)
	if err != nil {
		return nil, err
	}
	defer qrows.Close()
	for qrows.Next() {
		var id, pname, title string
		if err := qrows.Scan(&id, &pname, &title); err != nil {
			return nil, err
		}
		out = append(out, keyedLine{Key: lineKey("quote", id), Text: prefixBiz(pname, "견적 "+title)})
	}
	tasks, err := r.listTechWorkTaskLines(from, toEx, orgID, !plan)
	if err != nil {
		return nil, err
	}
	out = append(out, tasks...)
	return out, qrows.Err()
}

func prefixBiz(pname, title string) string {
	pname = strings.TrimSpace(pname)
	title = strings.TrimSpace(title)
	if pname == "" {
		return title
	}
	return "[" + pname + "] " + title
}

func (r *StatsRepo) listTechWorkTaskLines(from, toEx, orgID string, done bool) ([]keyedLine, error) {
	dateSQL := `COALESCE(NULLIF(TRIM(t.complete_date),''), NULLIF(TRIM(t.work_date),''), NULLIF(TRIM(t.due_date),''))`
	statusSQL := `t.status='complete'`
	if !done {
		statusSQL = `t.status NOT IN ('complete','cancelled')`
		dateSQL = `COALESCE(NULLIF(TRIM(t.work_date),''), NULLIF(TRIM(t.due_date),''))`
	}
	orgSQL, orgArgs, err := AppendOrgSQL("t", orgID)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.Query(`
		SELECT t.task_id, COALESCE(NULLIF(TRIM(p.name),''), ''), t.title
		FROM work_tasks t
		LEFT JOIN work_projects p ON p.project_id = t.project_id
		WHERE `+statusSQL+`
		  AND (t.work_type='sales' OR COALESCE(t.source_type,'')='sales_activity')
		  AND TRIM(COALESCE(`+dateSQL+`,'')) != ''
		  AND `+dateSQL+` >= ? AND `+dateSQL+` < ?`+orgSQL+`
		ORDER BY `+dateSQL+`, t.title`, append([]interface{}{from, toEx}, orgArgs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []keyedLine
	for rows.Next() {
		var id, pname, title string
		if err := rows.Scan(&id, &pname, &title); err != nil {
			return nil, err
		}
		out = append(out, keyedLine{Key: lineKey("task", id), Text: prefixBiz(pname, title)})
	}
	return out, rows.Err()
}

func (r *StatsRepo) composeUnmappedMntASTexts(p model.CompanyWeeklyPeriod, mapped map[string]bool, orgID string) (prev, plan string, err error) {
	excl, _ := mappedExcludeSQL(mapped)
	mntDone, doneNames, err := r.countUnmappedMnt(p.PrevFrom, p.PrevToEx, orgID, excl, false)
	if err != nil {
		return "", "", err
	}
	asDone, err := r.countUnmappedAS(p.PrevFrom, p.PrevToEx, orgID, excl)
	if err != nil {
		return "", "", err
	}
	mntPlan, planNames, err := r.countUnmappedMnt(p.ThisFrom, p.ThisToEx, orgID, excl, true)
	if err != nil {
		return "", "", err
	}
	return composePrevText(mntDone, doneNames, asDone, nil), composePlanText(mntPlan, planNames, nil, nil), nil
}

func (r *StatsRepo) countUnmappedMnt(from, toEx, orgID, excl string, planned bool) (int, []string, error) {
	var n int
	var names []string
	if planned {
		mntSQL, mntArgs := r.filterMnt(model.StatsMeetingFilter{OrgID: orgID, DateBasis: model.BasisVisit})
		mntSQL += companyWeeklyProjectTestSQL("v.project_id")
		args := append([]interface{}{from, toEx}, mntArgs...)
		err := r.db.QueryRow(`
			SELECT COUNT(DISTINCT v.customer_id) FROM maintenance_visits v
			WHERE v.visit_date >= ? AND v.visit_date < ?
			  AND TRIM(COALESCE(v.project_id,'')) NOT IN (`+excl+`)`+mntSQL, args...).Scan(&n)
		if err != nil {
			return 0, nil, err
		}
		rows, err := r.db.Query(`
			SELECT DISTINCT COALESCE(NULLIF(TRIM(c.org_name),''), v.customer_id)
			FROM maintenance_visits v
			LEFT JOIN customers c ON c.customer_id = v.customer_id
			WHERE v.visit_date >= ? AND v.visit_date < ?
			  AND TRIM(COALESCE(v.project_id,'')) NOT IN (`+excl+`)`+mntSQL+`
			ORDER BY 1`, args...)
		if err != nil {
			return n, nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return n, names, err
			}
			names = append(names, name)
		}
		return n, names, rows.Err()
	}
	mntSQL, mntArgs := r.filterMnt(model.StatsMeetingFilter{OrgID: orgID, DateBasis: model.BasisComplete})
	mntSQL += companyWeeklyProjectTestSQL("v.project_id")
	args := append([]interface{}{from, toEx}, mntArgs...)
	err := r.db.QueryRow(`
		SELECT COUNT(DISTINCT v.customer_id) FROM maintenance_visits v
		WHERE COALESCE(v.completed,0)=1
		  AND `+mntDoneDateSQL+` >= ? AND `+mntDoneDateSQL+` < ?
		  AND TRIM(COALESCE(v.project_id,'')) NOT IN (`+excl+`)`+mntSQL, args...).Scan(&n)
	if err != nil {
		return 0, nil, err
	}
	rows, err := r.db.Query(`
		SELECT DISTINCT COALESCE(NULLIF(TRIM(c.org_name),''), v.customer_id)
		FROM maintenance_visits v
		LEFT JOIN customers c ON c.customer_id = v.customer_id
		WHERE COALESCE(v.completed,0)=1
		  AND `+mntDoneDateSQL+` >= ? AND `+mntDoneDateSQL+` < ?
		  AND TRIM(COALESCE(v.project_id,'')) NOT IN (`+excl+`)`+mntSQL+`
		ORDER BY 1`, args...)
	if err != nil {
		return n, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return n, names, err
		}
		names = append(names, name)
	}
	return n, names, rows.Err()
}

func (r *StatsRepo) countUnmappedAS(from, toEx, orgID, excl string) (int, error) {
	asSQL, asArgs := r.filterAS(model.StatsMeetingFilter{OrgID: orgID, DateBasis: model.BasisComplete})
	asSQL += companyWeeklyProjectTestSQL("ar.project_id")
	var n int
	err := r.db.QueryRow(`
		SELECT COUNT(*) FROM as_receipts ar
		LEFT JOIN assets a ON a.asset_id = ar.asset_id
		WHERE TRIM(COALESCE(ar.complete_datetime,'')) != ''
		  AND ar.complete_datetime >= ? AND ar.complete_datetime < ?
		  AND TRIM(COALESCE(ar.project_id,'')) NOT IN (`+excl+`)`+asSQL, append([]interface{}{from, toEx}, asArgs...)...).Scan(&n)
	if err != nil {
		return 0, err
	}
	return n, nil
}
