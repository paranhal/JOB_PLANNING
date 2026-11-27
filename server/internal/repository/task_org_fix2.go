package repository

import (
	"database/sql"
	"log"
	"time"
)

const settingMigration124Done = "migration_124_done"

// applyTaskOrgFixV124 95-243: 동기화가 되돌린 박노선 점검 업무 2건을 다시 O05 로 정정. 한 번만 실행한다.
func applyTaskOrgFixV124(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration124Done).Scan(&done)
	if done != "" {
		return
	}
	up, err := leaveLedgerSQL("124_task_org_fix_park2.sql")
	if err != nil {
		log.Printf("124 task_org_fix: %v", err)
		return
	}
	if _, err := db.Exec(up); err != nil {
		log.Printf("124 task_org_fix apply: %v", err)
		return
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM task_org_fix_124`).Scan(&n)
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration124Done, now, now)
	log.Printf("124 task_org_fix: 업무 %d건의 소속 조직을 정정", n)
}
