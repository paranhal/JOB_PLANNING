package repository

import (
	"database/sql"
	"fmt"
	"math"
	"strings"

	"customer-support/internal/audit"
	"customer-support/internal/model"
)

// 95-257: 새 업무 등록의 공통 「업무 구성」 저장. 업무 + 하부 작업 + 사이트 + 공동 작업 + 배정을 한 트랜잭션으로 저장한다.
// 하부 작업은 work_tasks.parent_task_id + load_pct(95-226)로, 배정은 work_assignments(95-225)로 저장한다.

const (
	ComposeSingle = "single"
	ComposeSubs   = "subs"
	ComposeSites  = "sites"

	MaxComposeSubs = 50
)

// ComposeSub 하부 작업 한 줄. ToUserID 가 비어 있으면 「내가 수행」, 있으면 그 사용자에게 배정을 요청한다.
type ComposeSub struct {
	Name     string
	Load     *float64
	ToUserID string
}

// ComposeSiteAssign 사이트 하나를 다른 사용자에게 배정한다.
type ComposeSiteAssign struct{ CustomerID, ToUserID string }

// ComposeSpec 등록 요청의 공통 구성.
type ComposeSpec struct {
	Kind        string
	Subs        []ComposeSub
	AutoLoad    bool // 부하량을 서버가 균등 배분(33/33/34 처럼 합 100)
	SiteIDs     []string
	SiteAssigns []ComposeSiteAssign
	CollabScope string // "", org, members
	CollabUsers []string
	ActorUserID string
	ActorName   string
}

// Needed 단일 트랜잭션 저장이 필요한가. 아무 구성도 없으면 종전 CreateTask 경로를 그대로 쓴다.
func (s *ComposeSpec) Needed() bool {
	return s != nil && (len(s.Subs) > 0 || len(s.SiteAssigns) > 0 || strings.TrimSpace(s.CollabScope) != "")
}

// EqualLoads n 개를 합 100 이 되게 나눈다. 정수로 나누고 나머지는 마지막에 더한다(3개 → 33·33·34).
func EqualLoads(n int) []float64 {
	if n <= 0 {
		return nil
	}
	base := math.Floor(100 / float64(n))
	out := make([]float64, n)
	sum := 0.0
	for i := range out {
		out[i] = base
		sum += base
	}
	out[n-1] += 100 - sum
	return out
}

// Validate 구성 값을 저장 전에 검사한다. 부하량을 확정해 Subs[].Load 에 채운다.
func (r *WBRepo) ValidateCompose(t *model.WorkTask, s *ComposeSpec) error {
	if s == nil {
		return nil
	}
	switch s.Kind {
	case "", ComposeSingle:
		if len(s.Subs) > 0 {
			return fmt.Errorf("업무 구성이 「1개 작업」이면 하부 작업을 둘 수 없습니다")
		}
	case ComposeSubs:
		if len(s.SiteIDs) > 0 {
			return fmt.Errorf("하부 작업 구성에서는 사이트 목록을 함께 쓸 수 없습니다. 사이트는 「여러 개의 사이트」로 등록하세요")
		}
		if len(s.Subs) == 0 {
			return fmt.Errorf("하부 작업을 한 개 이상 입력하세요")
		}
		if len(s.Subs) > MaxComposeSubs {
			return fmt.Errorf("하부 작업은 최대 %d개까지입니다", MaxComposeSubs)
		}
		for i := range s.Subs {
			s.Subs[i].Name = strings.TrimSpace(s.Subs[i].Name)
			if s.Subs[i].Name == "" {
				return fmt.Errorf("하부 작업 이름을 모두 입력하세요")
			}
			if len([]rune(s.Subs[i].Name)) > 100 {
				return fmt.Errorf("하부 작업 이름은 100자까지입니다")
			}
		}
		if s.AutoLoad {
			for i, v := range EqualLoads(len(s.Subs)) {
				v := v
				s.Subs[i].Load = &v
			}
		} else {
			sum := 0.0
			for _, sub := range s.Subs {
				if sub.Load == nil || *sub.Load <= 0 {
					return fmt.Errorf("하부 작업 부하량을 모두 입력하세요(0보다 커야 합니다)")
				}
				sum += *sub.Load
			}
			if math.Abs(sum-100) > 0.01 {
				return fmt.Errorf("하부 작업 부하량 합계가 %.4g%% 입니다. 100%%가 되어야 합니다", sum)
			}
		}
	case ComposeSites:
		if len(s.Subs) > 0 {
			return fmt.Errorf("사이트 구성에서는 하부 작업을 둘 수 없습니다")
		}
		if strings.TrimSpace(t.ProjectID) == "" {
			return fmt.Errorf("「여러 개의 사이트」는 사업에 연결한 업무에서만 쓸 수 있습니다")
		}
		ids, err := uniqueCustomerIDs(s.SiteIDs, true)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return fmt.Errorf("사이트를 한 곳 이상 고르세요")
		}
		if err := r.AssertCustomersActive(ids); err != nil {
			return err
		}
		// 사업에 등록된(제외되지 않은) 사이트인지 500개씩 묶어 확인한다.
		for start := 0; start < len(ids); start += 500 {
			end := start + 500
			if end > len(ids) {
				end = len(ids)
			}
			part := ids[start:end]
			args := []any{t.ProjectID}
			for _, id := range part {
				args = append(args, id)
			}
			var n int
			if err := r.db.QueryRow(`SELECT COUNT(DISTINCT customer_id) FROM project_sites WHERE project_id=? AND is_active=1 AND status != 'excluded' AND customer_id IN (`+lookupPlaceholders(len(part))+`)`, args...).Scan(&n); err != nil {
				return err
			}
			if n != len(part) {
				return fmt.Errorf("이 사업에 등록되지 않은 사이트가 있습니다")
			}
		}
		s.SiteIDs = ids
	default:
		return fmt.Errorf("업무 구성이 올바르지 않습니다")
	}
	if s.Kind != ComposeSites {
		s.SiteAssigns = nil
	}
	switch s.CollabScope {
	case "", CollabOrg, CollabMembers:
	default:
		return fmt.Errorf("공동 작업 범위가 올바르지 않습니다")
	}
	var users []string
	seen := map[string]bool{}
	for _, id := range s.CollabUsers {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if !r.userActive(id) {
			return fmt.Errorf("공동 작업 구성원을 확인하세요")
		}
		users = append(users, id)
	}
	s.CollabUsers = users
	if s.CollabScope == CollabMembers && len(users) == 0 {
		return fmt.Errorf("지정한 조직원을 한 명 이상 고르세요")
	}
	if s.CollabScope != CollabMembers {
		s.CollabUsers = nil
	}
	for _, sub := range s.Subs {
		if err := r.checkAssignee(sub.ToUserID, s.ActorUserID); err != nil {
			return err
		}
	}
	site := map[string]bool{}
	for _, id := range s.SiteIDs {
		site[id] = true
	}
	for _, a := range s.SiteAssigns {
		if !site[strings.TrimSpace(a.CustomerID)] {
			return fmt.Errorf("배정 대상 사이트가 선택한 사이트에 없습니다")
		}
		if err := r.checkAssignee(a.ToUserID, s.ActorUserID); err != nil {
			return err
		}
	}
	return nil
}

func (r *WBRepo) userActive(id string) bool {
	var active int
	if err := r.db.QueryRow(`SELECT COALESCE(is_active,1) FROM users WHERE user_id=?`, id).Scan(&active); err != nil {
		return false
	}
	return active == 1
}

func (r *WBRepo) checkAssignee(to, actor string) error {
	to = strings.TrimSpace(to)
	if to == "" {
		return nil
	}
	if to == strings.TrimSpace(actor) {
		return fmt.Errorf("자신에게는 배정할 수 없습니다")
	}
	if !r.userActive(to) {
		return fmt.Errorf("배정받을 사용자를 확인하세요")
	}
	return nil
}

// CreateTaskComposite 업무와 구성(하부 작업·사이트·공동 작업·배정)을 한 트랜잭션으로 저장한다.
// 하나라도 실패하면 아무것도 저장되지 않는다. 번호 채번만 트랜잭션 밖에서 하므로 실패 시 번호가 비는 것은 허용한다.
func (r *WBRepo) CreateTaskComposite(t *model.WorkTask, s *ComposeSpec) (subIDs []string, err error) {
	if err := r.ValidateCompose(t, s); err != nil {
		return nil, err
	}
	if err := r.prepareNewTask(t); err != nil {
		return nil, err
	}
	// 번호를 미리 확보한다(채번은 자체 트랜잭션을 쓰므로 쓰기 트랜잭션 안에서 부르지 않는다).
	for i := range s.Subs {
		subIDs = append(subIDs, model.ChildTaskID(t.TaskID, i+1))
	}
	type asg struct{ id, targetType, targetID, label, to string }
	var asgs []asg
	nextAsg := func() (string, error) {
		n, e := NextSeq(r.db, "work_assignment")
		if e != nil {
			return "", e
		}
		return fmt.Sprintf("WAS-%04d", n), nil
	}
	for i, sub := range s.Subs {
		if strings.TrimSpace(sub.ToUserID) == "" {
			continue
		}
		id, e := nextAsg()
		if e != nil {
			return nil, e
		}
		asgs = append(asgs, asg{id, AssignTargetSubtask, subIDs[i], sub.Name, strings.TrimSpace(sub.ToUserID)})
	}
	for _, a := range s.SiteAssigns {
		id, e := nextAsg()
		if e != nil {
			return nil, e
		}
		var nm string
		_ = r.db.QueryRow(`SELECT COALESCE(NULLIF(TRIM(org_name),''), customer_id) FROM customers WHERE customer_id=?`, a.CustomerID).Scan(&nm)
		asgs = append(asgs, asg{id, AssignTargetSite, strings.TrimSpace(a.CustomerID), nm, strings.TrimSpace(a.ToUserID)})
	}
	pname := ""
	if strings.TrimSpace(t.ProjectID) != "" {
		pname = workProjectName(r.db, t.ProjectID)
	}

	tx, err := r.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := execWorkTaskInsert(tx, t); err != nil {
		return nil, err
	}
	if s.CollabScope != "" {
		if _, err := tx.Exec(`UPDATE work_tasks SET collab_scope=? WHERE task_id=?`, s.CollabScope, t.TaskID); err != nil {
			return nil, err
		}
		for _, id := range s.CollabUsers {
			if _, err := tx.Exec(`INSERT INTO work_collab_members(task_id,user_id,added_by,added_at) VALUES (?,?,?,?)`,
				t.TaskID, id, s.ActorUserID, nowStr()); err != nil {
				return nil, err
			}
		}
	}
	for i, sub := range s.Subs {
		child := *t
		child.TaskID = subIDs[i]
		child.ParentTaskID = t.TaskID
		child.Title = sub.Name
		child.Description = ""
		child.RecurrenceRole = ""
		child.Progress = 0
		child.Tags = ""
		if err := execWorkTaskInsert(tx, &child); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`UPDATE work_tasks SET load_pct=? WHERE task_id=?`, *sub.Load, child.TaskID); err != nil {
			return nil, err
		}
	}
	for _, id := range s.SiteIDs {
		var psid sql.NullString
		if err := tx.QueryRow(`SELECT id FROM project_sites WHERE project_id=? AND customer_id=? AND is_active=1 AND status != 'excluded' LIMIT 1`,
			t.ProjectID, id).Scan(&psid); err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		if _, err := tx.Exec(`INSERT INTO work_task_sites(task_id,customer_id,project_site_id) VALUES(?,?,?)`,
			t.TaskID, id, emptyToNullStr(psid.String)); err != nil {
			return nil, err
		}
	}
	for _, a := range asgs {
		if _, err := tx.Exec(`INSERT INTO work_assignments(id,task_id,target_type,target_id,target_label,project_id,project_name,activity_kind,from_user_id,to_user_id,status,created_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, a.id, t.TaskID, a.targetType, a.targetID, a.label, strings.TrimSpace(t.ProjectID), pname, "",
			s.ActorUserID, a.to, AssignPending, nowStr()); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	replaceTaskTags(r.db, t.TaskID, t.Tags)
	audit.Use(r.db)
	for _, a := range asgs {
		audit.LogWithReason(audit.ActionUpdate, "work_assignments", "id", a.id, "업무 배정 "+a.id,
			`{"status":""}`, fmt.Sprintf(`{"status":%q,"actor":%q}`, AssignPending, s.ActorUserID), "배정 요청: "+a.label+" → "+a.to)
	}
	return subIDs, nil
}

// SourceProjectID 접수(as)·방문(maintenance) 원본의 사업. 없으면 빈 문자열(95-257 연결 대상 잠금 판정).
func (r *WBRepo) SourceProjectID(workType, sourceID string) string {
	switch workType {
	case model.WBWorkAS:
		return sourceProjectID(r.db, model.WBSourceAS, sourceID)
	case model.WBWorkMaintenance:
		return sourceProjectID(r.db, model.WBSourceMaintenance, sourceID)
	}
	return ""
}

// DeleteTaskTree 방금 만든 업무와 딸린 하위 업무·배정·공동 작업을 지운다(등록 도중 실패했을 때의 되돌림).
func (r *WBRepo) DeleteTaskTree(taskID, reason string) {
	taskID = strings.TrimSpace(taskID)
	if r == nil || r.db == nil || taskID == "" {
		return
	}
	_, _ = r.db.Exec(`DELETE FROM work_assignments WHERE task_id=?`, taskID)
	_, _ = r.db.Exec(`DELETE FROM work_collab_members WHERE task_id=?`, taskID)
	rows, err := r.db.Query(`SELECT task_id FROM work_tasks WHERE parent_task_id=?`, taskID)
	if err == nil {
		var kids []string
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				kids = append(kids, id)
			}
		}
		rows.Close()
		for _, id := range kids {
			_ = r.DeleteTaskLogged(id, reason)
		}
	}
	_ = r.DeleteTaskLogged(taskID, reason)
}
