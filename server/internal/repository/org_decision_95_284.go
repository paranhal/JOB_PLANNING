package repository

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// 95-284 §4.2: 건의 소속 조직과 담당자(수행) 조직이 다를 때 사람이 고르는 세 가지 처리.
// 선택 전에는 아무것도 저장하지 않는다. 이 파일의 Apply 만이 소속·수행 조직·담당자를 함께 쓴다.

const (
	OrgDecisionAS    = "as"
	OrgDecisionTask  = "task"
	OrgDecisionVisit = "visit"

	OrgChoiceTransfer = "transfer" // 소속 이전: 건의 소속을 담당자 조직으로 옮긴다
	OrgChoiceKeep     = "keep"     // 소속 유지·타조직 수행: 소속은 그대로, 수행 조직만 담당자 조직으로 확정
	OrgChoiceChange   = "change"   // 담당자 변경: 소속 조직 사람으로 다시 정한다(조직 값은 바뀌지 않는다)

	OrgDecisionMinReason = 5
)

var (
	ErrOrgDecisionReason   = errors.New("사유를 5자 이상 적어 주세요")
	ErrOrgDecisionChoice   = errors.New("처리 방식을 선택해 주세요")
	ErrOrgDecisionNotFound = errors.New("대상을 찾을 수 없습니다")
	ErrOrgDecisionAssignee = errors.New("담당자를 찾을 수 없습니다")
	ErrOrgDecisionSame     = errors.New("소속과 수행 조직이 같아 선택할 필요가 없습니다")
	ErrOrgDecisionVisit    = errors.New("정기점검 방문은 소속 이전을 할 수 없습니다(계획 소속 기준)")
	ErrOrgDecisionChangeIn = errors.New("담당자 변경은 소속 조직 사람만 고를 수 있습니다")
)

type orgDecisionTable struct {
	table, pk, nameCol, uidCol string
}

func orgDecisionSpec(kind string) (orgDecisionTable, bool) {
	switch kind {
	case OrgDecisionAS:
		return orgDecisionTable{"as_receipts", "as_id", "assigned_to", "assigned_user_id"}, true
	case OrgDecisionTask:
		return orgDecisionTable{"work_tasks", "task_id", "assignee", "assignee_user_id"}, true
	case OrgDecisionVisit:
		return orgDecisionTable{"maintenance_visits", "visit_id", "assignee", "assignee_user_id"}, true
	}
	return orgDecisionTable{}, false
}

// OrgDecisionTarget 선택 화면이 보여 주는 한 건.
type OrgDecisionTarget struct {
	Kind, ID, Title string
	OrgID           string // 소속 조직
	PerformOrgID    string // 확정된 수행 조직(없으면 "")
	AssigneeName    string
	AssigneeUserID  string
}

// OrgDecisionInput Apply 의 입력.
type OrgDecisionInput struct {
	Kind, ID, Choice string
	NewAssigneeID    string // 새 담당자 user_id (모든 선택에서 필수)
	Reason           string
	ActorID, Actor   string
}

type OrgDecisionRepo struct{ db *sql.DB }

func NewOrgDecisionRepo(db *sql.DB) *OrgDecisionRepo { return &OrgDecisionRepo{db: db} }

func (r *OrgDecisionRepo) orgOf(kind, id string) (string, error) {
	var org string
	var err error
	switch kind {
	case OrgDecisionAS:
		err = r.db.QueryRow(`SELECT COALESCE(org_id,'') FROM as_receipts WHERE as_id=?`, id).Scan(&org)
	case OrgDecisionTask:
		err = r.db.QueryRow(`SELECT COALESCE(org_id,'') FROM work_tasks WHERE task_id=?`, id).Scan(&org)
	case OrgDecisionVisit:
		err = r.db.QueryRow(`SELECT COALESCE(p.org_id,'') FROM maintenance_visits v
			JOIN maintenance_plans p ON p.plan_id=v.plan_id WHERE v.visit_id=?`, id).Scan(&org)
	default:
		return "", ErrOrgDecisionNotFound
	}
	if err == sql.ErrNoRows {
		return "", ErrOrgDecisionNotFound
	}
	return strings.TrimSpace(org), err
}

// Load 대상 한 건을 읽는다.
func (r *OrgDecisionRepo) Load(kind, id string) (*OrgDecisionTarget, error) {
	sp, ok := orgDecisionSpec(kind)
	id = strings.TrimSpace(id)
	if !ok || id == "" {
		return nil, ErrOrgDecisionNotFound
	}
	org, err := r.orgOf(kind, id)
	if err != nil {
		return nil, err
	}
	t := &OrgDecisionTarget{Kind: kind, ID: id, OrgID: org}
	if err := r.db.QueryRow(`SELECT COALESCE(perform_org_id,''), COALESCE(`+sp.nameCol+`,''), COALESCE(`+sp.uidCol+`,'')
		FROM `+sp.table+` WHERE `+sp.pk+`=?`, id).Scan(&t.PerformOrgID, &t.AssigneeName, &t.AssigneeUserID); err != nil {
		return nil, err
	}
	switch kind {
	case OrgDecisionAS:
		_ = r.db.QueryRow(`SELECT COALESCE(as_number,'') FROM as_receipts WHERE as_id=?`, id).Scan(&t.Title)
	case OrgDecisionTask:
		_ = r.db.QueryRow(`SELECT COALESCE(title,'') FROM work_tasks WHERE task_id=?`, id).Scan(&t.Title)
	case OrgDecisionVisit:
		_ = r.db.QueryRow(`SELECT COALESCE(c.name,'') FROM maintenance_visits v LEFT JOIN customers c ON c.customer_id=v.customer_id WHERE v.visit_id=?`, id).Scan(&t.Title)
	}
	return t, nil
}

// Mismatch 소속과 담당자 조직이 달라 선택이 필요한가. 이미 수행 조직이 담당자 조직으로 확정된 건은 아니다.
func OrgDecisionNeeded(ownOrg, performOrg, assigneeOrg string) bool {
	own, perf, as := strings.TrimSpace(ownOrg), strings.TrimSpace(performOrg), strings.TrimSpace(assigneeOrg)
	if own == "" || as == "" || own == OrgAll || as == OrgAll {
		return false
	}
	if own == as {
		return false
	}
	return perf != as
}

// Apply 선택 결과를 한 트랜잭션으로 저장하고 data_change_logs 에 남긴다.
func (r *OrgDecisionRepo) Apply(in OrgDecisionInput) error {
	reason := strings.TrimSpace(in.Reason)
	if utf8.RuneCountInString(reason) < OrgDecisionMinReason {
		return ErrOrgDecisionReason
	}
	switch in.Choice {
	case OrgChoiceTransfer, OrgChoiceKeep, OrgChoiceChange:
	default:
		return ErrOrgDecisionChoice
	}
	sp, ok := orgDecisionSpec(in.Kind)
	if !ok {
		return ErrOrgDecisionNotFound
	}
	cur, err := r.Load(in.Kind, in.ID)
	if err != nil {
		return err
	}
	uid := strings.TrimSpace(in.NewAssigneeID)
	var name, uorg string
	if uid != "" {
		err = r.db.QueryRow(`SELECT COALESCE(NULLIF(TRIM(full_name),''),username), COALESCE(org_id,'') FROM users
			WHERE user_id=? AND is_active=1 AND TRIM(COALESCE(deleted_at,''))=''
			  AND role IN ('admin','org_admin','tech','office','support','receipt','sales')`, uid).Scan(&name, &uorg)
	}
	if uid == "" || err != nil {
		return ErrOrgDecisionAssignee
	}
	uorg = strings.TrimSpace(uorg)
	if uorg == "" || cur.OrgID == "" {
		return ErrOrgDecisionAssignee
	}

	newOrg, newPerform := cur.OrgID, ""
	switch in.Choice {
	case OrgChoiceTransfer:
		if in.Kind == OrgDecisionVisit {
			return ErrOrgDecisionVisit
		}
		if uorg == cur.OrgID {
			return ErrOrgDecisionSame
		}
		newOrg = uorg
	case OrgChoiceKeep:
		if uorg == cur.OrgID {
			return ErrOrgDecisionSame
		}
		newPerform = uorg
	case OrgChoiceChange:
		if !UserInOrg(uorg, cur.OrgID) {
			return ErrOrgDecisionChangeIn
		}
	}

	before := map[string]string{"org_id": cur.OrgID, "perform_org_id": cur.PerformOrgID, "assignee": cur.AssigneeName, "assignee_user_id": cur.AssigneeUserID}
	after := map[string]string{"org_id": newOrg, "perform_org_id": newPerform, "assignee": name, "assignee_user_id": uid, "choice": in.Choice}
	bj, _ := json.Marshal(before)
	aj, _ := json.Marshal(after)

	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	set := sp.nameCol + `=?, ` + sp.uidCol + `=?, perform_org_id=?, org_decision_reason=?`
	args := []any{name, uid, newPerform, reason}
	if in.Kind != OrgDecisionVisit {
		set += `, org_id=?`
		args = append(args, newOrg)
	}
	args = append(args, in.ID)
	if _, err := tx.Exec(`UPDATE `+sp.table+` SET `+set+` WHERE `+sp.pk+`=?`, args...); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO data_change_logs (log_id, occurred_at, user_id, username, user_name,
			action, table_name, pk_column, entity_id, entity_label, summary, before_json, after_json, rolled_back, reason)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,0,?)`,
		"L"+uuid.New().String(), time.Now().Format("2006-01-02 15:04:05"), in.ActorID, in.Actor, in.Actor,
		"update", sp.table, sp.pk, in.ID, cur.Title, "조직 귀속 선택("+in.Choice+")", string(bj), string(aj), reason); err != nil {
		return err
	}
	return tx.Commit()
}

// FindStaffAnyOrg 조직과 무관하게 사용자 ID·로그인명·표시명으로 활성 내부 직원 한 명을 찾는다.
// 같은 이름이 둘 이상이면 모호하므로 nil(선택 화면으로 보내지 않고 기존 오류를 낸다).
func (r *UserRepo) FindStaffAnyOrg(idOrName string) *UserOrgBrief {
	idOrName = strings.TrimSpace(idOrName)
	if r == nil || r.db == nil || idOrName == "" {
		return nil
	}
	rows, err := r.db.Query(`SELECT user_id, COALESCE(org_id,'') FROM users
		WHERE is_active=1 AND TRIM(COALESCE(deleted_at,''))='' AND role IN ('admin','org_admin','tech','office','support','receipt','sales')
		  AND (user_id=? OR username=? OR TRIM(COALESCE(full_name,''))=?)`, idOrName, idOrName, idOrName)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []UserOrgBrief
	for rows.Next() {
		var b UserOrgBrief
		if rows.Scan(&b.UserID, &b.OrgID) == nil {
			b.OrgID = strings.TrimSpace(b.OrgID)
			out = append(out, b)
		}
	}
	if len(out) != 1 {
		return nil
	}
	return &out[0]
}

type UserOrgBrief struct{ UserID, OrgID string }
