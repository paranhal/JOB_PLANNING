package repository

import (
	"strings"

	"customer-support/internal/model"
)

// 95-262 #3: 그룹을 지정한 일반 업무는 구성원마다 자기 업무(카드)를 둔다.
// 대표(주담당)의 업무가 원 업무이고, 나머지 구성원은 source_type='work_group',
// source_id=원 업무 ID, source_role='member:<user_id>' 인 업무를 가진다(기존 유니크 인덱스, 마이그레이션 없음).
// 완료는 사람별이다. 원 업무를 고치면 아직 끝나지 않은 구성원 업무에 제목·일정을 맞춘다.

func isGroupMainTask(t *model.WorkTask) bool {
	return t != nil && strings.TrimSpace(t.TaskID) != "" && strings.TrimSpace(t.WorkGroupID) != "" &&
		strings.TrimSpace(t.SourceType) == ""
}

// SyncGroupMemberTasks 원 업무 main 기준으로 구성원 업무를 만들고·맞추고·정리한다(여러 번 불러도 같은 결과).
func (r *WBRepo) SyncGroupMemberTasks(main *model.WorkTask) error {
	if r == nil || r.db == nil || !isGroupMainTask(main) {
		return nil
	}
	gid := strings.TrimSpace(main.WorkGroupID)
	keep := map[string]bool{}
	keepName := map[string]bool{}
	for _, uid := range r.activeGroupMemberIDs(gid) {
		if uid == strings.TrimSpace(main.AssigneeUserID) {
			continue
		}
		name := r.userFullName(uid)
		if name == "" {
			continue
		}
		keep[uid] = true
		keepName[name] = true
		role := asMemberRole(uid)
		existing, err := r.GetTaskBySource(model.WBSourceWorkGroup, main.TaskID, role)
		if err != nil {
			return err
		}
		if existing == nil {
			t := *main
			t.TaskID = ""
			t.SourceType = model.WBSourceWorkGroup
			t.SourceID = main.TaskID
			t.SourceRole = role
			t.Assignee = name
			t.AssigneeUserID = uid
			t.AssigneeSource = model.WBAssigneeSourceManual
			t.Status = model.WBTaskWaiting
			t.Progress = 0
			t.CompleteDate = ""
			t.CompleteNote = ""
			if err := r.CreateTask(&t); err != nil {
				return err
			}
			continue
		}
		if existing.Status == model.WBTaskComplete {
			continue
		}
		before := *existing
		existing.Title = main.Title
		existing.Description = main.Description
		existing.Priority = main.Priority
		existing.WorkDate = main.WorkDate
		existing.DueDate = main.DueDate
		existing.StartTime = main.StartTime
		existing.EndTime = main.EndTime
		existing.DurationMin = main.DurationMin
		if r.syncMayWriteOrg(existing.TaskID, "group_member", existing.OrgID, main.OrgID) {
			existing.OrgID = main.OrgID
		}
		existing.WorkGroupID = gid
		if asMemberTaskSame(&before, existing) {
			continue
		}
		if err := r.UpdateTask(existing); err != nil {
			return err
		}
	}
	if err := r.dropGroupMemberSupport(main.TaskID, keep, keepName); err != nil {
		return err
	}
	return r.deleteGroupMemberTasks(main.TaskID, keep)
}

// dropGroupMemberSupport 자기 업무가 생긴 구성원은 원 업무의 지원 참여자에서 뺀다(한 사람에게 카드가 둘 생기지 않게).
func (r *WBRepo) dropGroupMemberSupport(mainID string, keep, keepName map[string]bool) error {
	ms, err := r.ListMembers(mainID)
	if err != nil {
		return err
	}
	var rest []model.WorkTaskMember
	changed := false
	for _, m := range ms {
		if m.Role != model.WBMemberSupport {
			continue
		}
		if keep[strings.TrimSpace(m.UserID)] || keepName[strings.TrimSpace(m.Assignee)] {
			changed = true
			continue
		}
		rest = append(rest, m)
	}
	if !changed {
		return nil
	}
	return r.ReplaceSupportMembers(mainID, rest)
}

func (r *WBRepo) deleteGroupMemberTasks(mainID string, keep map[string]bool) error {
	rows, err := r.db.Query(`SELECT task_id, source_role, COALESCE(status,'') FROM work_tasks
		 WHERE source_type=? AND source_id=? AND source_role LIKE 'member:%'`, model.WBSourceWorkGroup, mainID)
	if err != nil {
		return err
	}
	var del []string
	for rows.Next() {
		var id, role, st string
		if rows.Scan(&id, &role, &st) != nil {
			continue
		}
		if keep[strings.TrimPrefix(role, asMemberRolePrefix)] || st == model.WBTaskComplete {
			continue
		}
		del = append(del, id)
	}
	rows.Close()
	for _, id := range del {
		if err := r.DeleteTask(id); err != nil {
			return err
		}
	}
	return nil
}

// DeleteGroupMemberTasks 원 업무를 지울 때 끝나지 않은 구성원 업무도 함께 지운다.
func (r *WBRepo) DeleteGroupMemberTasks(mainID string) error {
	if r == nil || r.db == nil || strings.TrimSpace(mainID) == "" {
		return nil
	}
	return r.deleteGroupMemberTasks(strings.TrimSpace(mainID), nil)
}
