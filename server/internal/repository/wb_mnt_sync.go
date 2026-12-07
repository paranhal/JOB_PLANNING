package repository

import (
	"strings"

	"customer-support/internal/model"
)

// 정기점검 방문(maintenance_visits) ↔ 일일업무(work_tasks) 일정 동기화.
// 점검 일정 화면에서 방문일·담당자를 바꾸면 연결된 일일업무도 같은 날짜로 옮긴다.

const mntTaskLinkSelect = `
	SELECT t.task_id, COALESCE(t.work_date,''), COALESCE(t.due_date,''),
	       COALESCE(t.start_time,''), COALESCE(t.end_time,''), COALESCE(t.duration_min,30),
	       COALESCE(t.assignee,''), COALESCE(t.title,''), COALESCE(t.description,''),
	       COALESCE(t.status,'waiting'), COALESCE(t.project_id,''), COALESCE(t.assignee_source,''),
	       v.visit_date, COALESCE(v.assignee,''), COALESCE(v.product_type,''),
	       COALESCE(v.completed,0), COALESCE(NULLIF(TRIM(v.completed_date),''), ''),
	       COALESCE(v.project_id,''),
	       COALESCE(NULLIF(TRIM(cfg.short_name),''), c.org_name),
	       COALESCE(NULLIF(TRIM(cfg.org_id),''), NULLIF(TRIM(c.org_id),''), ''),
	       COALESCE(v.start_time,''), COALESCE(v.end_time,''), COALESCE(v.duration_min,0),
	       COALESCE(t.source_id,''), COALESCE(t.org_id,'')
	FROM work_tasks t
	JOIN maintenance_visits v ON v.visit_id = t.source_id
	JOIN customers c ON c.customer_id = v.customer_id
	LEFT JOIN maintenance_site_config cfg ON cfg.customer_id = v.customer_id
	WHERE t.source_type = 'maintenance'`

type mntTaskLink struct {
	taskID, workDate, dueDate, startTime, endTime              string
	durationMin                                                int
	assignee, title, desc, status, taskProject, assigneeSource string
	visitDate, visitAssignee, productType                      string
	completed                                                  bool
	completedDate, visitProject, siteName, orgID               string
	visitStart, visitEnd                                       string
	visitDuration                                              int
	visitID, taskOrg                                           string
}

func (r *WBRepo) queryMntTaskLinks(where string, args ...interface{}) ([]mntTaskLink, error) {
	rows, err := r.db.Query(mntTaskLinkSelect+where, args...)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var out []mntTaskLink
	for rows.Next() {
		var l mntTaskLink
		var done int
		if err := rows.Scan(&l.taskID, &l.workDate, &l.dueDate, &l.startTime, &l.endTime,
			&l.durationMin, &l.assignee, &l.title, &l.desc, &l.status, &l.taskProject, &l.assigneeSource,
			&l.visitDate, &l.visitAssignee, &l.productType, &done, &l.completedDate,
			&l.visitProject, &l.siteName, &l.orgID,
			&l.visitStart, &l.visitEnd, &l.visitDuration, &l.visitID, &l.taskOrg); err != nil {
			return nil, err
		}
		l.completed = done != 0
		out = append(out, l)
	}
	return out, rows.Err()
}

// SyncMaintenanceTaskFromVisit 방문 1건의 일정·담당자를 연결된 일일업무에 반영한다.
func (r *WBRepo) SyncMaintenanceTaskFromVisit(visitID string) (bool, error) {
	visitID = strings.TrimSpace(visitID)
	if visitID == "" {
		return false, nil
	}
	links, err := r.queryMntTaskLinks(` AND t.source_id = ?`, visitID)
	if err != nil || len(links) == 0 {
		return false, err
	}
	changed := false
	for _, l := range links {
		ok, err := r.applyMntTaskLink(l)
		if err != nil {
			return changed, err
		}
		changed = changed || ok
	}
	return changed, nil
}

// SyncMaintenanceBoard 정기점검 방문을 기준으로 일일업무를 정리한다.
// 끊긴 업무 삭제 → 미생성 방문 보충 → 완료 상태 → 일자·담당자 순으로 맞춘다.
func (r *WBRepo) SyncMaintenanceBoard() {
	r.SyncMaintenanceBoardRange("", "")
}

// SyncMaintenanceBoardRange 화면에서 보는 기간(+여유)만 맞춘다. from·to가 비면 전체.
func (r *WBRepo) SyncMaintenanceBoardRange(from, to string) {
	r.SyncMaintenanceBoardRangeForOrg(from, to, OrgAll)
}

func (r *WBRepo) SyncMaintenanceBoardRangeForOrg(from, to, orgID string) {
	if strings.TrimSpace(orgID) == "" || orgID == OrgAll {
		_, _ = r.DeleteOrphanMaintenanceTasks()
	}
	_, _ = r.EnsureMaintenanceTasksBetweenForOrg(from, to, orgID)
	_ = r.BackfillMaintenanceTaskStatuses()
	_, _ = r.SyncMaintenanceTaskDatesRangeForOrg(from, to, orgID)
}

// EnsureMaintenanceTasks 아직 일일업무가 없는 방문에 대해 work_tasks 를 만든다.
// 완료된 방문도 통계 처리와 업무처리현황 조치가 맞도록 보충한다.
// ×로 내린 건(행이 남아 배정일만 빈 경우)은 다시 만들지 않는다.
func (r *WBRepo) EnsureMaintenanceTasks() (int, error) {
	return r.EnsureMaintenanceTasksBetween("", "")
}

func (r *WBRepo) EnsureMaintenanceTasksBetween(from, to string) (int, error) {
	return r.EnsureMaintenanceTasksBetweenForOrg(from, to, OrgAll)
}

func mntSiteOrgSQL(orgID string) (string, []interface{}) {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" || orgID == OrgAll {
		return "", nil
	}
	return ` AND COALESCE(NULLIF(TRIM(cfg.org_id),''), NULLIF(TRIM(c.org_id),''))=?`, []interface{}{orgID}
}

func (r *WBRepo) EnsureMaintenanceTasksBetweenForOrg(from, to, orgID string) (int, error) {
	return r.ensureMaintenanceTasks(from, to, orgID, "")
}

// EnsureMaintenanceTaskForVisit 이 방문의 일일업무가 없으면 그 방문만 만든다.
func (r *WBRepo) EnsureMaintenanceTaskForVisit(visitID string) (string, error) {
	visitID = strings.TrimSpace(visitID)
	if visitID == "" || r == nil {
		return "", nil
	}
	if t, err := r.GetTaskBySource(model.WBSourceMaintenance, visitID); err != nil || t != nil {
		if t == nil {
			return "", err
		}
		return t.TaskID, nil
	}
	if _, err := r.ensureMaintenanceTasks("", "", OrgAll, visitID); err != nil {
		return "", err
	}
	t, err := r.GetTaskBySource(model.WBSourceMaintenance, visitID)
	if err != nil || t == nil {
		return "", err
	}
	return t.TaskID, nil
}

func (r *WBRepo) ensureMaintenanceTasks(from, to, orgID, visitID string) (int, error) {
	q := `
		SELECT v.visit_id, v.visit_date, COALESCE(v.assignee,''), COALESCE(v.product_type,''),
		       COALESCE(NULLIF(TRIM(cfg.short_name),''), c.org_name),
		       COALESCE(v.completed,0), COALESCE(NULLIF(TRIM(v.completed_date),''), ''),
		       COALESCE(v.project_id,''),
		       COALESCE(NULLIF(TRIM(cfg.org_id),''), NULLIF(TRIM(c.org_id),''), ''),
		       COALESCE(v.work_group_id,''),
		       COALESCE(v.start_time,''), COALESCE(v.end_time,''), COALESCE(v.duration_min,0)
		FROM maintenance_visits v
		JOIN customers c ON c.customer_id = v.customer_id
		LEFT JOIN maintenance_site_config cfg ON cfg.customer_id = v.customer_id
		WHERE NOT EXISTS (
		    SELECT 1 FROM work_tasks t
		    WHERE t.source_type = 'maintenance' AND t.source_id = v.visit_id
		  )`
	args := []interface{}{}
	if id := strings.TrimSpace(visitID); id != "" {
		q += ` AND v.visit_id=?`
		args = append(args, id)
	}
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	if from != "" && to != "" {
		q += ` AND v.visit_date >= ? AND v.visit_date <= ?`
		args = append(args, from, to)
	}
	frag, extra := mntSiteOrgSQL(orgID)
	q += frag
	args = append(args, extra...)
	q += ` ORDER BY v.visit_date, v.sort_order`
	rows, err := r.db.Query(q, args...)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return 0, nil
		}
		return 0, err
	}
	defer rows.Close()

	n := 0
	for rows.Next() {
		var id, date, assignee, product, site, doneDate, projectID, visitOrg, groupID, startT, endT string
		var completed, visitDur int
		if err := rows.Scan(&id, &date, &assignee, &product, &site, &completed, &doneDate, &projectID, &visitOrg, &groupID, &startT, &endT, &visitDur); err != nil {
			return n, err
		}
		workDate := date
		status := model.WBTaskWaiting
		if completed == 1 {
			status = model.WBTaskComplete
			if strings.TrimSpace(doneDate) != "" {
				workDate = strings.TrimSpace(doneDate)
			}
		}
		num := model.FormatMaintenanceVisitNumber(workDate, product)
		visitOrg = r.maintenanceTaskOrg(id, assignee, visitOrg)
		t := &model.WorkTask{
			WorkType:    model.WBWorkMaintenance,
			ProjectID:   strings.TrimSpace(projectID),
			Title:       model.FormatMaintenanceWorkTitle(site, num),
			Description: model.FormatMaintenanceDescription(product, site),
			DueDate:     date,
			WorkDate:    workDate,
			StartTime:   strings.TrimSpace(startT),
			EndTime:     strings.TrimSpace(endT),
			DurationMin: 30,
			Status:      status,
			Priority:    model.WBPriorityNormal,
			Assignee:    assignee,
			SourceType:  model.WBSourceMaintenance,
			SourceID:    id,
			ReceiptDate: date,
			OrgID:       strings.TrimSpace(visitOrg),
			WorkGroupID: strings.TrimSpace(groupID),
		}
		if visitDur > 0 {
			t.DurationMin = visitDur
		} else if t.StartTime != "" && t.EndTime != "" {
			if got, ok := model.VisitSiteDurationMin(t.StartTime, t.EndTime); ok && got > 0 {
				t.DurationMin = got
			}
		}
		if completed == 1 {
			t.CompleteDate = workDate
		}
		if err := r.CreateTask(t); err != nil {
			return n, err
		}
		if ms, err := NewMaintenanceRepo(r.db).ListVisitAssignees(id); err == nil && len(ms) > 0 {
			var supports []model.WorkTaskMember
			for _, m := range ms {
				if m.Role == model.WBMemberSupport {
					supports = append(supports, model.WorkTaskMember{Assignee: m.AssigneeName, Role: model.WBMemberSupport})
				}
			}
			_ = r.ReplaceSupportMembers(t.TaskID, supports)
		}
		n++
	}
	return n, rows.Err()
}

// SyncMaintenanceTaskDates 방문일과 어긋난 일일업무를 일괄 정렬한다(화면 진입 시 자가 보정).
func (r *WBRepo) SyncMaintenanceTaskDates() (int, error) {
	return r.SyncMaintenanceTaskDatesRange("", "")
}

func (r *WBRepo) SyncMaintenanceTaskDatesRange(from, to string) (int, error) {
	return r.SyncMaintenanceTaskDatesRangeForOrg(from, to, OrgAll)
}

func (r *WBRepo) SyncMaintenanceTaskDatesRangeForOrg(from, to, orgID string) (int, error) {
	where := ``
	args := []interface{}{}
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	if from != "" && to != "" {
		where = ` AND (
			(v.visit_date >= ? AND v.visit_date <= ?)
			OR (TRIM(COALESCE(t.work_date,'')) != '' AND t.work_date >= ? AND t.work_date <= ?)
			OR (TRIM(COALESCE(t.due_date,'')) != '' AND t.due_date >= ? AND t.due_date <= ?)
		)`
		args = append(args, from, to, from, to, from, to)
	}
	frag, extra := mntSiteOrgSQL(orgID)
	where += frag
	args = append(args, extra...)
	links, err := r.queryMntTaskLinks(where, args...)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, l := range links {
		ok, err := r.applyMntTaskLink(l)
		if err != nil {
			return n, err
		}
		if ok {
			n++
		}
	}
	return n, nil
}

// applyMntTaskLink 방문 정보에 맞춰 업무 한 건을 고친다. 바꾼 게 있으면 true.
// 미완료: 방문 예정일을 바꾸면 배정일도 그 날로 옮긴다. ×로 내린 건만 배정일을 비워 둔다.
// 완료: 예정일(due)만 방문일에 맞추고 실적일(work_date)은 유지한다.
func (r *WBRepo) applyMntTaskLink(l mntTaskLink) (bool, error) {
	visitDate := strings.TrimSpace(l.visitDate)
	if visitDate == "" {
		return false, nil
	}

	done := l.completed || l.status == model.WBTaskComplete
	dueDate := visitDate
	workDate := strings.TrimSpace(l.workDate)
	moved := false
	if done {
		if workDate == "" {
			if strings.TrimSpace(l.completedDate) != "" {
				workDate = strings.TrimSpace(l.completedDate)
			} else {
				workDate = visitDate
			}
		}
	} else if workDate == "" {
		// ×로 내린 미완료 건은 대기열에 둔다.
	} else if workDate != visitDate {
		moved = true
		workDate = visitDate
	}

	assignee := strings.TrimSpace(l.assignee)
	healed := false
	if strings.TrimSpace(l.assigneeSource) != model.WBAssigneeSourceManual {
		if v := strings.TrimSpace(l.visitAssignee); v != "" {
			assignee = v
		}
	} else if assignee == "" {
		// 95-221 ②: 수동(manual)이라도 일일업무 담당이 비어 있으면 방문 담당으로 채운다. 겹침 처리·편집 등으로 담당이 빠진 채
		// 고착되던 문제를 막는다. 담당이 있는 수동 값은 종전대로 유지한다.
		if v := strings.TrimSpace(l.visitAssignee); v != "" {
			assignee = v
			healed = true
		}
	}
	projectID := strings.TrimSpace(l.taskProject)
	if p := strings.TrimSpace(l.visitProject); p != "" {
		projectID = p
	}

	title := l.title
	if strings.HasPrefix(strings.TrimSpace(title), "[점검]") {
		title = model.FormatMaintenanceWorkTitle(l.siteName,
			model.FormatMaintenanceVisitNumber(visitDate, l.productType))
	}
	desc := strings.TrimSpace(l.desc)
	// 설명에서 점검대상(제품)을 읽어 카드 색을 정하므로 자동 생성 문구는 다시 만든다.
	if desc == "" || strings.HasSuffix(desc, "정기점검") || strings.HasSuffix(desc, "정기 점검") {
		desc = model.FormatMaintenanceDescription(l.productType, l.siteName)
	}

	start, end := l.startTime, l.endTime
	dur := l.durationMin
	nSeg, _ := r.CountStoredPlanSegments(l.taskID)
	if nSeg > 0 {
		plan, _ := r.ListPlanSegmentsOrVirtual(model.WorkTask{TaskID: l.taskID, WorkDate: l.workDate, StartTime: l.startTime, EndTime: l.endTime, DurationMin: l.durationMin})
		envSt, envEn, envDur := model.EnvelopeFromPlanSegments(plan)
		envSt, envEn = clockHHMM(envSt), clockHHMM(envEn)
		vSt, vEn := clockHHMM(l.visitStart), clockHHMM(l.visitEnd)
		if envSt != "" {
			start, end = envSt, envEn
			if envDur > 0 {
				dur = envDur
			}
			if (vSt != envSt || vEn != envEn) && l.visitID != "" {
				_ = r.PushEnvelopeToVisit(l.visitID, envSt, envEn, dur)
			}
		}
	} else if strings.TrimSpace(l.visitStart) != "" || strings.TrimSpace(l.visitEnd) != "" {
		start, end = strings.TrimSpace(l.visitStart), strings.TrimSpace(l.visitEnd)
		if l.visitDuration > 0 {
			dur = l.visitDuration
		}
	}
	if nSeg == 0 && l.visitDuration > 0 {
		dur = l.visitDuration
	}
	// 미완료 건을 옮긴 날짜에서 같은 담당자 일정과 겹치면 시각을 비워 자동 배치에 맡긴다.
	// 방문 조치에서 넣은 시각은 그대로 두고 겹침은 경고만 한다.
	if moved && !done && start != "" && strings.TrimSpace(l.visitStart) == "" && strings.TrimSpace(l.visitEnd) == "" {
		overlap, err := r.AssigneeTimeOverlaps(workDate, assignee, start, end, l.taskID)
		if err != nil {
			return false, err
		}
		if overlap {
			start, end = "", ""
		}
	}

	// 소속이 이미 있으면 다시 정하지 않는다(사용자가 바로잡은 값을 동기화가 되돌리지 않게). 비었을 때만 담당자→계획→사이트 순으로 채운다.
	orgID := ""
	if strings.TrimSpace(l.taskOrg) == "" {
		orgID = r.maintenanceTaskOrg(l.visitID, assignee, strings.TrimSpace(l.orgID))
	}
	if workDate == strings.TrimSpace(l.workDate) && dueDate == strings.TrimSpace(l.dueDate) &&
		assignee == strings.TrimSpace(l.assignee) && title == l.title && desc == strings.TrimSpace(l.desc) &&
		start == l.startTime && end == l.endTime && dur == l.durationMin && projectID == strings.TrimSpace(l.taskProject) {
		if orgID == "" {
			return false, nil
		}
		res, err := r.db.Exec(`UPDATE work_tasks SET org_id=? WHERE task_id=? AND TRIM(COALESCE(org_id,''))=''`, orgID, l.taskID)
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		return n > 0, nil
	}

	if start != "" && end != "" {
		if got, ok := model.VisitSiteDurationMin(start, end); ok && got > 0 {
			dur = got
		} else {
			dur = model.DurationFromTimes(start, end)
		}
	}
	_, err := r.db.Exec(`
		UPDATE work_tasks
		SET work_date=?, due_date=?, start_time=?, end_time=?, duration_min=?,
		    assignee=?, title=?, description=?, project_id=?,
		    org_id=CASE WHEN TRIM(COALESCE(org_id,''))='' THEN COALESCE(NULLIF(?,''), org_id) ELSE org_id END,
		    updated_at=CURRENT_TIMESTAMP
		WHERE task_id=?`,
		workDate, dueDate, start, end, model.NormalizeDurationMin(dur),
		assignee, title, desc, nullStr(projectID), orgID, l.taskID)
	if err != nil {
		return false, err
	}
	if healed {
		// 채운 뒤에는 방문 담당을 다시 따라가게 수동 표시를 풀고(비수동), 담당 ID도 맞춘다.
		before := rowJSON(r.db, "work_tasks", "task_id", l.taskID)
		_, uid := bindStaff(r.db, assignee, "")
		if _, err := r.db.Exec(`UPDATE work_tasks SET assignee_user_id=?, assignee_source='' WHERE task_id=?`, nullIfEmpty(uid), l.taskID); err == nil {
			logUpdateWithReason(r.db, "work_tasks", "task_id", l.taskID, "정기점검 일일업무 담당 자동 복구 "+l.taskID, before, "담당이 빈 수동 업무를 방문 담당으로 채움(95-221)")
		}
	}
	return true, nil
}

// DeleteOrphanMaintenanceTasks 방문이 사라진 정기점검 업무를 지운다.
// 방문 자체가 하나도 없으면(테이블 초기화 등) 안전하게 아무것도 하지 않는다.
func (r *WBRepo) DeleteOrphanMaintenanceTasks() (int, error) {
	var visits int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM maintenance_visits`).Scan(&visits); err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return 0, nil
		}
		return 0, err
	}
	if visits == 0 {
		return 0, nil
	}
	res, err := r.db.Exec(`
		DELETE FROM work_tasks
		WHERE source_type='maintenance'
		  AND TRIM(COALESCE(source_id,'')) != ''
		  AND source_id NOT IN (SELECT visit_id FROM maintenance_visits)`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// DeleteTasksBySource 원본(AS·정기점검)이 사라질 때 연결된 일일업무를 정리한다.
func (r *WBRepo) DeleteTasksBySource(sourceType, sourceID string) error {
	sourceType = strings.TrimSpace(sourceType)
	sourceID = strings.TrimSpace(sourceID)
	if sourceType == "" || sourceID == "" {
		return nil
	}
	_, _ = r.db.Exec(`DELETE FROM work_task_tags WHERE task_id IN (
		SELECT task_id FROM work_tasks WHERE source_type=? AND source_id=?)`, sourceType, sourceID)
	_, _ = r.db.Exec(`DELETE FROM work_task_members WHERE task_id IN (
		SELECT task_id FROM work_tasks WHERE source_type=? AND source_id=?)`, sourceType, sourceID)
	_, err := r.db.Exec(`DELETE FROM work_tasks WHERE source_type=? AND source_id=?`, sourceType, sourceID)
	if err != nil && strings.Contains(err.Error(), "no such table") {
		return nil
	}
	return err
}

func (r *WBRepo) DeleteTaskLogged(id, reason string) error {
	id = strings.TrimSpace(id)
	if r == nil || r.db == nil || id == "" {
		return nil
	}
	label := id
	if t, _ := r.GetTask(id); t != nil && strings.TrimSpace(t.Title) != "" {
		label = t.Title
	}
	return touchDeleteWithReason(r.db, "work_tasks", "task_id", id, label, reason, func() error {
		return r.DeleteTask(id)
	})
}

func (r *WBRepo) UpdateTaskLogged(id, reason string, fn func() error) error {
	id = strings.TrimSpace(id)
	if r == nil || r.db == nil || id == "" {
		if fn != nil {
			return fn()
		}
		return nil
	}
	label := id
	if t, _ := r.GetTask(id); t != nil && strings.TrimSpace(t.Title) != "" {
		label = t.Title
	}
	before := rowJSON(r.db, "work_tasks", "task_id", id)
	if fn != nil {
		if err := fn(); err != nil {
			return err
		}
	}
	logUpdateWithReason(r.db, "work_tasks", "task_id", id, label, before, reason)
	return nil
}

func (r *WBRepo) DeleteTask(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	_ = r.deleteGroupMemberTasks(id, nil) // 95-262 #3: 그룹 원 업무를 지우면 끝나지 않은 구성원 업무도 함께
	for _, q := range []string{
		`DELETE FROM work_task_item_segments WHERE item_id IN (SELECT item_id FROM work_task_items WHERE task_id=?)`,
		`DELETE FROM work_task_item_assignees WHERE item_id IN (SELECT item_id FROM work_task_items WHERE task_id=?)`,
		`DELETE FROM work_task_item_assets WHERE item_id IN (SELECT item_id FROM work_task_items WHERE task_id=?)`,
		`DELETE FROM work_task_items WHERE task_id=?`,
		`DELETE FROM work_task_departures WHERE task_id=?`,
		`DELETE FROM work_task_segments WHERE task_id=?`,
		`DELETE FROM work_task_tags WHERE task_id=?`,
		`DELETE FROM work_task_sites WHERE task_id=?`,
		`DELETE FROM work_task_assets WHERE task_id=?`,
		`DELETE FROM work_task_parts_used WHERE task_id=?`,
		`DELETE FROM work_activities WHERE task_id=?`,
		`DELETE FROM work_actions WHERE task_id=?`,
		`DELETE FROM attachments WHERE ref_id=? AND ref_type IN ('work_task','work_activity')`,
	} {
		_, _ = r.db.Exec(q, id)
	}
	_, err := r.db.Exec(`DELETE FROM work_tasks WHERE task_id=?`, id)
	if err != nil && strings.Contains(err.Error(), "no such table") {
		return nil
	}
	return err
}

func (r *WBRepo) TaskIDsBySource(sourceType, sourceID string) []string {
	if r == nil || r.db == nil {
		return nil
	}
	sourceType = strings.TrimSpace(sourceType)
	sourceID = strings.TrimSpace(sourceID)
	if sourceType == "" || sourceID == "" {
		return nil
	}
	rows, err := r.db.Query(`SELECT task_id FROM work_tasks WHERE source_type=? AND source_id=?`, sourceType, sourceID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil && strings.TrimSpace(id) != "" {
			out = append(out, id)
		}
	}
	return out
}

func (r *WBRepo) TaskCooperationID(taskID string) string {
	if r == nil || r.db == nil {
		return ""
	}
	var s string
	err := r.db.QueryRow(`SELECT COALESCE(cooperation_id,'') FROM work_tasks WHERE task_id=?`, strings.TrimSpace(taskID)).Scan(&s)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

// maintenanceTaskOrg 95-242: 점검 방문 일일업무의 소속 조직.
// 담당자의 조직(한 조직으로 정해질 때) → 점검계획 조직 → 사이트·고객 조직 순이다.
// 예전에는 사이트·고객의 조직만 써서, 도서관 사업 고객으로 등록된 사이트를 다른 사업팀 직원이 맡아도 도서관사업팀 업무가 됐다.
func (r *WBRepo) maintenanceTaskOrg(visitID, assignee, siteOrg string) string {
	if org := r.assigneeHomeOrg(assignee); org != "" {
		return org
	}
	var planOrg string
	if strings.TrimSpace(visitID) != "" {
		_ = r.db.QueryRow(`SELECT COALESCE(NULLIF(TRIM(p.org_id),''),'') FROM maintenance_visits v
			JOIN maintenance_plans p ON p.plan_id=v.plan_id WHERE v.visit_id=?`, visitID).Scan(&planOrg)
	}
	if planOrg = strings.TrimSpace(planOrg); planOrg != "" {
		return planOrg
	}
	return strings.TrimSpace(siteOrg)
}

// assigneeHomeOrg 이름으로 찾은 재직 사용자의 소속 조직. 같은 이름이 여러 조직에 있거나 조직이 없으면 빈 값.
func (r *WBRepo) assigneeHomeOrg(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	rows, err := r.db.Query(`SELECT DISTINCT TRIM(COALESCE(org_id,'')) FROM users
		WHERE full_name=? AND COALESCE(is_active,1)=1 AND TRIM(COALESCE(deleted_at,''))=''
		  AND TRIM(COALESCE(org_id,''))<>'' AND org_id<>?`, name, model.OrgIDUnassigned)
	if err != nil {
		return ""
	}
	defer rows.Close()
	var orgs []string
	for rows.Next() {
		var o string
		if rows.Scan(&o) == nil && o != "" {
			orgs = append(orgs, o)
		}
	}
	if len(orgs) == 1 {
		return orgs[0]
	}
	return ""
}
