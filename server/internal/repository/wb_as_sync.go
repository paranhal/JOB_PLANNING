package repository

import (
	"database/sql"
	"log"
	"strings"

	"customer-support/internal/model"
)

func applyWorkTaskAssigneeSource(db *sql.DB) {
	if db == nil {
		return
	}
	if _, err := db.Exec(`ALTER TABLE work_tasks ADD COLUMN assignee_source TEXT NOT NULL DEFAULT ''`); err != nil &&
		!strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		log.Printf("046 assignee_source: %v", err)
	}
	_, _ = db.Exec(`
		UPDATE work_tasks
		   SET assignee_source = ?
		 WHERE source_type = ?
		   AND TRIM(COALESCE(assignee_source,'')) = ''`,
		model.WBAssigneeSourceAS, model.WBSourceAS)
}

// SyncASDailyTask 담당자가 있는 AS를 일일업무(work_tasks)에 맞춘다. §42.2 · §42.3
// 예정일이 없어도 행을 만든다(날짜는 비움). 담당자가 없으면 연결된 행을 지운다.
// assignee_source='manual' 인 담당자는 AS 쪽 변경으로 덮지 않는다.
// 조회 화면에서 부르지 않는다. 접수·수정·담당자·예정일·완료 저장과 일일 정리에서만.
// 일일 정리는 이미 있는 업무의 자산 연결을 채우지 않는다. 접수 저장은 SyncASDailyTaskFromReceipt.
func (r *WBRepo) SyncASDailyTask(as *model.ASReceipt) error {
	return r.syncASDailyTask(as, false)
}

// SyncASDailyTaskFromReceipt 접수 저장·수정에서 부른다. 업무를 맞추고 접수 자산을 work_task_assets에 복사한다.
func (r *WBRepo) SyncASDailyTaskFromReceipt(as *model.ASReceipt) error {
	return r.syncASDailyTask(as, true)
}

func (r *WBRepo) syncASDailyTask(as *model.ASReceipt, copyAsset bool) error {
	if err := r.syncASDailyTaskMain(as, copyAsset); err != nil {
		return err
	}
	// 95-262 #11: 조치에 작업 시각이 있으면 일정표 업무의 시각·구간에 반영한다(접수·조치 저장에서는 항상, 일일 정리에서는 시각이 비었을 때만).
	if err := r.ApplyASActionSetTimes(as.ASID, !copyAsset); err != nil {
		log.Printf("AS 조치 시각 반영 실패 %s: %v", as.ASID, err)
	}
	// 95-262 #7·#8: 그룹 배정이면 그룹원 각자의 일정·칸반에도 같은 일정이 올라가게 한다.
	return r.syncASGroupMemberTasks(as)
}

func (r *WBRepo) syncASDailyTaskMain(as *model.ASReceipt, copyAsset bool) error {
	if r == nil || r.db == nil || as == nil || strings.TrimSpace(as.ASID) == "" {
		return nil
	}
	if strings.TrimSpace(as.Status) == "cancelled" {
		return r.deleteASDailyTasksExceptSplits(as.ASID)
	}
	// 95-82: 작업 항목에 연결된 AS 는 상위 작업 일정 안에서만 수행한다.
	// ReconcileASDailyTasks / SyncASDailyTask 가 별도 work_tasks 막대를 만들지 않게 기존 일일업무도 지운다.
	if r.ASLinkedToWorkItem(as.ASID) {
		return r.deleteASDailyTasksExceptSplits(as.ASID)
	}
	assignee := strings.TrimSpace(as.AssignedTo)
	assigneeUID := strings.TrimSpace(as.AssignedUserID)
	existing, err := r.GetTaskBySource(model.WBSourceAS, as.ASID)
	if err != nil {
		return err
	}
	if assignee == "" && assigneeUID == "" {
		if existing == nil {
			return nil
		}
		if existing.Status == model.WBTaskComplete || existing.Status == "cancelled" {
			return nil
		}
		return r.deleteASDailyTasksExceptSplits(as.ASID)
	}

	visit := strings.TrimSpace(as.VisitScheduledDate)
	if err := model.RequireAppDateYear(visit); err != nil {
		log.Printf("AS 일일업무: %s 예정일 무시(%q)", as.ASID, visit)
		visit = ""
	}
	title := model.FormatASWorkTitle(as.OrgName, as.ASNumber)
	wantOrg := strings.TrimSpace(as.OrgID)
	if existing == nil {
		t := &model.WorkTask{
			WorkType:       model.WBWorkAS,
			Title:          title,
			Description:    as.Symptom,
			DueDate:        planDue(visit, r.ASPlanEnd(as.ASID)),
			WorkDate:       visit,
			DurationMin:    30,
			Status:         model.WBTaskWaiting,
			Priority:       model.WBPriorityNormal,
			Assignee:       assignee,
			AssigneeUserID: assigneeUID,
			AssigneeSource: model.WBAssigneeSourceAS,
			SourceType:     model.WBSourceAS,
			SourceID:       as.ASID,
			CustomerID:     as.CustomerID,
			OrgID:          wantOrg,
			WorkGroupID:    as.WorkGroupID,
		}
		if model.CanReopenAS(as.Status) {
			t.Status = model.WBTaskComplete
			t.Progress = 100
		}
		if err := r.CreateTask(t); err != nil {
			return err
		}
		return r.ensureASTaskAsset(t.TaskID, as.AssetID)
	}

	before := *existing
	split, err := r.HasASAssetSplit(as.ASID)
	if err != nil {
		return err
	}
	if !split {
		existing.Title = title
	}
	if strings.TrimSpace(existing.Description) == "" {
		existing.Description = as.Symptom
	}
	if strings.TrimSpace(existing.CustomerID) == "" {
		existing.CustomerID = as.CustomerID
	}
	existing.DueDate = planDue(visit, r.ASPlanEnd(as.ASID))
	nSeg, _ := r.CountStoredPlanSegments(existing.TaskID)
	if nSeg == 0 && strings.TrimSpace(existing.StartTime) == "" {
		existing.WorkDate = visit
	}
	if model.RequireAppDateYear(existing.WorkDate) != nil {
		existing.WorkDate = visit
	}
	if !existing.AssigneeIsManual() {
		existing.Assignee = assignee
		existing.AssigneeUserID = assigneeUID
		existing.AssigneeSource = model.WBAssigneeSourceAS
	}
	if !split && model.CanReopenAS(as.Status) {
		existing.Status = model.WBTaskComplete
		if existing.Progress < 100 {
			existing.Progress = 100
		}
	}
	if r.syncMayWriteOrg(existing.TaskID, "as_sync", existing.OrgID, wantOrg) && wantOrg != "" {
		existing.OrgID = wantOrg
	}
	if gid := strings.TrimSpace(as.WorkGroupID); gid != "" || strings.TrimSpace(existing.WorkGroupID) == "" {
		existing.WorkGroupID = as.WorkGroupID
	}
	if asDailyTaskUnchanged(&before, existing) {
		if copyAsset && !split {
			return r.ensureASTaskAsset(existing.TaskID, as.AssetID)
		}
		return nil
	}
	if err := r.UpdateTask(existing); err != nil {
		return err
	}
	if copyAsset && !split {
		return r.ensureASTaskAsset(existing.TaskID, as.AssetID)
	}
	return nil
}

func asDailyTaskUnchanged(a, b *model.WorkTask) bool {
	if a == nil || b == nil {
		return false
	}
	return a.Title == b.Title &&
		a.Description == b.Description &&
		a.CustomerID == b.CustomerID &&
		a.DueDate == b.DueDate &&
		a.WorkDate == b.WorkDate &&
		a.Assignee == b.Assignee &&
		a.AssigneeUserID == b.AssigneeUserID &&
		a.AssigneeSource == b.AssigneeSource &&
		a.Status == b.Status &&
		a.Progress == b.Progress &&
		a.OrgID == b.OrgID &&
		a.WorkGroupID == b.WorkGroupID
}

// ListUndatedASTasks 예정일·배정일이 비어 있는 AS 일일업무. 일정표 위 「날짜 미정」 줄. §42.2
func (r *WBRepo) ListUndatedASTasks() ([]model.WorkTask, error) {
	return r.ListUndatedASTasksForOrg(OrgAll)
}

func (r *WBRepo) ListUndatedASTasksForOrg(orgID string) ([]model.WorkTask, error) {
	if r == nil || r.db == nil {
		return nil, nil
	}
	where := `
		WHERE t.source_type = ?
		  AND (TRIM(COALESCE(t.assignee,'')) != '' OR TRIM(COALESCE(t.assignee_user_id,'')) != '')
		  AND TRIM(COALESCE(t.work_date,'')) = ''
		  AND TRIM(COALESCE(t.due_date,'')) = ''
		  AND COALESCE(t.status,'') NOT IN ('complete','cancelled')`
	args := []interface{}{model.WBSourceAS}
	frag, extra := workTaskVisibleOrgSQL("t", orgID)
	rows, err := r.db.Query(workTaskSelect+where+frag+`
		ORDER BY t.title, t.task_id`, append(args, extra...)...)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	return scanWorkTasks(rows)
}

func (r *WBRepo) deleteOrphanASDailyTasks() (int, error) {
	res, err := r.db.Exec(`
		DELETE FROM work_tasks
		 WHERE source_type = ?
		   AND TRIM(COALESCE(source_id,'')) != ''
		 AND source_id NOT IN (SELECT as_id FROM as_receipts)
		 AND TRIM(COALESCE(source_role,'')) NOT LIKE 'asset:%'`, model.WBSourceAS)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return 0, nil
		}
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// ReconcileASDailyTasks 저장 경로에서 놓친 AS↔일일업무를 하루 한 번 맞춘다. §42.4
// 조회 GET 에서 부르지 않는다. RunWorkListHousekeeping 에서만.
// 잘못된 예정일 한 건이 나머지를 멈추지 않는다.
func ReconcileASDailyTasks(db *sql.DB) (int, error) {
	if db == nil {
		return 0, nil
	}
	wb := NewWBRepo(db)
	rows, err := db.Query(`
		SELECT ar.as_id, ar.as_number, COALESCE(ar.status,''), COALESCE(ar.assigned_to,''),
		       COALESCE(ar.assigned_user_id,''), COALESCE(ar.visit_scheduled_date,''), COALESCE(ar.symptom,''), ar.customer_id,
		       COALESCE(c.org_name,''), COALESCE(ar.org_id,''), COALESCE(ar.work_group_id,'')
		  FROM as_receipts ar
		  JOIN customers c ON c.customer_id = ar.customer_id`)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return 0, nil
		}
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var as model.ASReceipt
		if err := rows.Scan(&as.ASID, &as.ASNumber, &as.Status, &as.AssignedTo, &as.AssignedUserID,
			&as.VisitScheduledDate, &as.Symptom, &as.CustomerID, &as.OrgName, &as.OrgID, &as.WorkGroupID); err != nil {
			log.Printf("AS 일일업무 정리 행 읽기 실패: %v", err)
			continue
		}
		if err := wb.SyncASDailyTask(&as); err != nil {
			log.Printf("AS 일일업무 정리 실패 %s: %v", as.ASID, err)
			continue
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return n, err
	}
	if _, err := wb.deleteOrphanASDailyTasks(); err != nil {
		return n, err
	}
	return n, nil
}
