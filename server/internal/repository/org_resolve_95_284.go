package repository

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// 95-284 §4.4: 선택 대기 목록(org_resolve_pending) 조회·처리. 처리는 사람이 사유와 함께 한다.

type OrgPendingRow struct {
	ID                        int64
	Kind, EntityID, Source    string
	CurrentOrg, WantedOrg     string
	Title                     string
	Status, Reason, CreatedAt string
}

// ListOrgPending status 가 빈 값이면 open. scopeOrg 가 빈 값/OrgAll 이면 전체, 아니면 현재 소속 또는 원본 조직이 그 조직인 건만.
func ListOrgPending(db *sql.DB, scopeOrg, status string) ([]OrgPendingRow, error) {
	if status == "" {
		status = OrgPendingOpen
	}
	q := `SELECT p.pending_id,p.entity_kind,p.entity_id,p.source,p.current_org,p.wanted_org,COALESCE(t.title,''),p.status,p.reason,p.created_at
		FROM org_resolve_pending p LEFT JOIN work_tasks t ON t.task_id=p.entity_id WHERE p.status=?`
	args := []any{status}
	if s := strings.TrimSpace(scopeOrg); s != "" && s != OrgAll {
		q += ` AND (p.current_org=? OR p.wanted_org=?)`
		args = append(args, s, s)
	}
	rows, err := db.Query(q+` ORDER BY p.pending_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OrgPendingRow
	for rows.Next() {
		var r OrgPendingRow
		if err := rows.Scan(&r.ID, &r.Kind, &r.EntityID, &r.Source, &r.CurrentOrg, &r.WantedOrg, &r.Title, &r.Status, &r.Reason, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ResolveOrgPending ids 를 일괄 처리한다. accept=원본 조직으로 이전, dismiss=현재 소속 유지.
// scopeOrg 가 OrgAll 이 아니면 현재 소속이 scopeOrg 인 건만 처리한다(타 조직 건은 건너뜀). 처리 건수를 돌려준다.
func ResolveOrgPending(db *sql.DB, ids []int64, action, reason, actorID, actor, scopeOrg string) (int, error) {
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) < OrgDecisionMinReason {
		return 0, ErrOrgDecisionReason
	}
	if action != OrgPendingAccepted && action != OrgPendingDismissed {
		return 0, ErrOrgDecisionChoice
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	done := 0
	now := time.Now().Format("2006-01-02 15:04:05")
	for _, id := range ids {
		var kind, eid, cur, want string
		err := tx.QueryRow(`SELECT entity_kind,entity_id,current_org,wanted_org FROM org_resolve_pending WHERE pending_id=? AND status='open'`, id).Scan(&kind, &eid, &cur, &want)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return 0, err
		}
		if s := strings.TrimSpace(scopeOrg); s != "" && s != OrgAll && s != cur {
			continue
		}
		if action == OrgPendingAccepted && kind == "task" {
			var live string
			if err := tx.QueryRow(`SELECT COALESCE(org_id,'') FROM work_tasks WHERE task_id=?`, eid).Scan(&live); err != nil {
				continue
			}
			bj, _ := json.Marshal(map[string]string{"org_id": live})
			aj, _ := json.Marshal(map[string]string{"org_id": want})
			if _, err := tx.Exec(`UPDATE work_tasks SET org_id=? WHERE task_id=?`, want, eid); err != nil {
				return 0, err
			}
			if _, err := tx.Exec(`INSERT INTO data_change_logs (log_id, occurred_at, user_id, username, user_name, action, table_name, pk_column, entity_id, entity_label, summary, before_json, after_json, rolled_back, reason)
				VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,0,?)`,
				"L"+uuid.New().String(), now, actorID, actor, actor, "update", "work_tasks", "task_id", eid, "", "조직 선택 대기 처리(이전)", string(bj), string(aj), reason); err != nil {
				return 0, err
			}
		}
		if _, err := tx.Exec(`UPDATE org_resolve_pending SET status=?, reason=?, resolved_at=?, resolved_by=? WHERE pending_id=?`, action, reason, now, actorID, id); err != nil {
			return 0, err
		}
		done++
	}
	return done, tx.Commit()
}
