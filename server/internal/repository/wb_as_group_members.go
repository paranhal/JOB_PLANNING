package repository

import (
	"strings"

	"customer-support/internal/model"
)

// 95-262 #7·#8: AS 를 그룹에 배정하면 그룹원 개인마다 work_tasks 한 행을 둔다.
// 담당자(접수의 assigned_to)의 원 업무는 source_role=” 그대로이고,
// 나머지 그룹원의 업무는 source_role='member:<user_id>' 로 구분한다(기존 유니크 인덱스 사용, 마이그레이션 없음).
// 완료는 사람별이다. 접수가 완료(재개 가능 상태)이면 그룹원 업무도 완료로 맞춘다.
const asMemberRolePrefix = "member:"

func asMemberRole(userID string) string { return asMemberRolePrefix + strings.TrimSpace(userID) }

func (r *WBRepo) activeGroupMemberIDs(groupID string) []string {
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return nil
	}
	rows, err := r.db.Query(`SELECT DISTINCT user_id FROM work_group_members
		 WHERE group_id=? AND left_on IS NULL ORDER BY id`, groupID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var uid string
		if rows.Scan(&uid) == nil && strings.TrimSpace(uid) != "" {
			out = append(out, strings.TrimSpace(uid))
		}
	}
	return out
}

func (r *WBRepo) userFullName(userID string) string {
	var n string
	_ = r.db.QueryRow(`SELECT COALESCE(full_name,'') FROM users WHERE user_id=?`, userID).Scan(&n)
	return strings.TrimSpace(n)
}

// deleteASMemberTasks keepUsers 에 없는 그룹원 업무를 지운다. 완료된 업무는 이력이라 남긴다.
func (r *WBRepo) deleteASMemberTasks(asID string, keepUsers map[string]bool) error {
	rows, err := r.db.Query(`SELECT task_id, source_role, COALESCE(status,'') FROM work_tasks
		 WHERE source_type=? AND source_id=? AND source_role LIKE 'member:%'`, model.WBSourceAS, asID)
	if err != nil {
		return err
	}
	var del []string
	for rows.Next() {
		var id, role, st string
		if rows.Scan(&id, &role, &st) != nil {
			continue
		}
		uid := strings.TrimPrefix(role, asMemberRolePrefix)
		if keepUsers[uid] || st == model.WBTaskComplete {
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

func (r *WBRepo) syncASGroupMemberTasks(as *model.ASReceipt) error {
	if r == nil || r.db == nil || as == nil || strings.TrimSpace(as.ASID) == "" {
		return nil
	}
	main, err := r.GetTaskBySource(model.WBSourceAS, as.ASID)
	if err != nil {
		return err
	}
	gid := strings.TrimSpace(as.WorkGroupID)
	if main == nil || gid == "" {
		return r.deleteASMemberTasks(as.ASID, nil)
	}
	keep := map[string]bool{}
	for _, uid := range r.activeGroupMemberIDs(gid) {
		if uid == strings.TrimSpace(main.AssigneeUserID) {
			continue
		}
		keep[uid] = true
		role := asMemberRole(uid)
		existing, err := r.GetTaskBySource(model.WBSourceAS, as.ASID, role)
		if err != nil {
			return err
		}
		if existing == nil {
			// 이미 완료된 접수에는 새로 만들지 않는다(일일 정리가 과거 이력·건수를 부풀리지 않게).
			if model.CanReopenAS(as.Status) {
				continue
			}
			t := *main
			t.TaskID = ""
			t.SourceRole = role
			t.Assignee = r.userFullName(uid)
			t.AssigneeUserID = uid
			t.AssigneeSource = model.WBAssigneeSourceAS
			t.WorkGroupID = gid
			t.Status = model.WBTaskWaiting
			t.Progress = 0
			if err := r.CreateTask(&t); err != nil {
				return err
			}
			continue
		}
		before := *existing // 값 복사(슬라이스 필드는 비교하지 않는다)
		existing.Title = main.Title
		existing.Description = main.Description
		existing.DueDate = main.DueDate
		existing.WorkDate = main.WorkDate
		existing.StartTime = main.StartTime
		existing.EndTime = main.EndTime
		existing.DurationMin = main.DurationMin
		if r.syncMayWriteOrg(existing.TaskID, "as_group_member", existing.OrgID, main.OrgID) {
			existing.OrgID = main.OrgID
		}
		existing.WorkGroupID = gid
		if model.CanReopenAS(as.Status) {
			existing.Status = model.WBTaskComplete
			if existing.Progress < 100 {
				existing.Progress = 100
			}
		}
		if asMemberTaskSame(&before, existing) {
			continue
		}
		if err := r.UpdateTask(existing); err != nil {
			return err
		}
	}
	return r.deleteASMemberTasks(as.ASID, keep)
}

func asMemberTaskSame(a, b *model.WorkTask) bool {
	return a.Title == b.Title && a.Description == b.Description && a.DueDate == b.DueDate &&
		a.WorkDate == b.WorkDate && a.StartTime == b.StartTime && a.EndTime == b.EndTime &&
		a.DurationMin == b.DurationMin && a.OrgID == b.OrgID && a.WorkGroupID == b.WorkGroupID &&
		a.Status == b.Status && a.Progress == b.Progress
}
