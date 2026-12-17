package repository

import (
	"database/sql"
	"time"
)

const settingMigration136Done = "migration_136_done"

// applyOrgPerformV136 95-284 §4.1: 소속≠수행 조직 건을 선택 화면에서 확정할 때 쓰는 수행 조직 컬럼과 사유.
// 컬럼 생성만 한다. 기존 행의 org_id·perform_org_id 는 건드리지 않는다(기본값 빈 문자열).
func applyOrgPerformV136(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration136Done).Scan(&done)
	if done != "" {
		return
	}
	for _, t := range []string{"as_receipts", "work_tasks", "maintenance_visits"} {
		addNamedColumn(db, t, "perform_org_id", `ALTER TABLE `+t+` ADD COLUMN perform_org_id TEXT NOT NULL DEFAULT ''`)
		addNamedColumn(db, t, "org_decision_reason", `ALTER TABLE `+t+` ADD COLUMN org_decision_reason TEXT NOT NULL DEFAULT ''`)
	}
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration136Done, now, now)
}
