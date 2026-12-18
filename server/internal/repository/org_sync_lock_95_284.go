package repository

import (
	"database/sql"
	"strings"
	"time"
)

// 95-284 §4.4: 동기화(AS→업무, 점검·영업 원본→업무, 기동 보정)는 기존 행의 org_id 를 쓰지 않는다.
// 원본과 조직이 다르면 org_resolve_pending 에 한 번만 기록하고, 사람이 /admin/org-resolve 에서 정한다.

const (
	settingMigration137Done = "migration_137_done"
	// SettingOrgSyncLock "0" 이면 잠금 해제(예전처럼 동기화가 org_id 를 덮어쓴다). 비어 있으면 잠금.
	SettingOrgSyncLock = "org_sync_lock"

	OrgPendingOpen      = "open"
	OrgPendingAccepted  = "accepted"  // 원본 조직으로 이전
	OrgPendingDismissed = "dismissed" // 현재 소속 유지
)

// applyOrgResolvePendingV137 테이블 생성만 한다. 기존 행은 건드리지 않는다.
func applyOrgResolvePendingV137(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration137Done).Scan(&done)
	if done != "" {
		return
	}
	_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS org_resolve_pending (
		pending_id   INTEGER PRIMARY KEY AUTOINCREMENT,
		entity_kind  TEXT NOT NULL,
		entity_id    TEXT NOT NULL,
		source       TEXT NOT NULL DEFAULT '',
		current_org  TEXT NOT NULL DEFAULT '',
		wanted_org   TEXT NOT NULL DEFAULT '',
		status       TEXT NOT NULL DEFAULT 'open',
		reason       TEXT NOT NULL DEFAULT '',
		created_at   TEXT NOT NULL DEFAULT '',
		resolved_at  TEXT NOT NULL DEFAULT '',
		resolved_by  TEXT NOT NULL DEFAULT '',
		UNIQUE(entity_kind, entity_id, wanted_org)
	)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_org_resolve_pending_status ON org_resolve_pending(status)`)
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration137Done, now, now)
}

// OrgSyncLocked 동기화 잠금 여부. 기본은 잠금.
func OrgSyncLocked(db *sql.DB) bool {
	if db == nil {
		return true
	}
	var v string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, SettingOrgSyncLock).Scan(&v)
	return strings.TrimSpace(v) != "0"
}

type pendingExec interface {
	Exec(query string, args ...any) (sql.Result, error)
}

// recordOrgPending 같은 (종류·번호·원본조직)은 한 번만 기록한다. 새로 기록했으면 true.
func recordOrgPending(db pendingExec, kind, id, source, current, wanted string) bool {
	id, wanted = strings.TrimSpace(id), strings.TrimSpace(wanted)
	if db == nil || id == "" || wanted == "" || strings.TrimSpace(current) == wanted {
		return false
	}
	res, err := db.Exec(`INSERT OR IGNORE INTO org_resolve_pending(entity_kind,entity_id,source,current_org,wanted_org,status,created_at)
		VALUES(?,?,?,?,?,'open',?)`, kind, id, source, strings.TrimSpace(current), wanted, time.Now().Format("2006-01-02 15:04:05"))
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

// syncMayWriteOrg 동기화가 기존 행의 org_id 를 쓸 수 있는가. 잠금이면 false 이고 pending 에 기록한다.
func (r *WBRepo) syncMayWriteOrg(taskID, source, current, wanted string) bool {
	wanted = strings.TrimSpace(wanted)
	if wanted == "" || strings.TrimSpace(current) == wanted {
		return true // 바꿀 것이 없다
	}
	if OrgSyncLocked(r.db) {
		recordOrgPending(r.db, "task", taskID, source, current, wanted)
		return false
	}
	return true
}
