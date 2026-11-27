package repository

import (
	"database/sql"
	"log"
	"time"
)

const settingMigration123Done = "migration_123_done"

// applyTaskOrgFixV123 95-242: 박노선(O05) 작성 공주시청 점검 업무 2건의 소속 조직 정정. 한 번만 실행한다.
func applyTaskOrgFixV123(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration123Done).Scan(&done)
	if done != "" {
		return
	}
	up, err := leaveLedgerSQL("123_task_org_fix_park.sql")
	if err != nil {
		log.Printf("123 task_org_fix: %v", err)
		return
	}
	if _, err := db.Exec(up); err != nil {
		log.Printf("123 task_org_fix apply: %v", err)
		return
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM task_org_fix_123`).Scan(&n)
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration123Done, now, now)
	log.Printf("123 task_org_fix: 업무 %d건의 소속 조직을 정정", n)
}
