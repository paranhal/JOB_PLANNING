package repository

import (
	"database/sql"
	"log"
	"time"
)

const settingMigration128Done = "migration_128_done"

// applyWorkTaskCategoryCodeV128 95-224 §1: work_tasks.category_code 컬럼을 만들고 activity_kind 값을 복사한다. 1회.
func applyWorkTaskCategoryCodeV128(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration128Done).Scan(&done)
	if done != "" {
		return
	}
	if !tableHasColumn(db, "work_tasks", "category_code") {
		if _, err := db.Exec(`ALTER TABLE work_tasks ADD COLUMN category_code TEXT`); err != nil {
			log.Printf("128 category_code 컬럼: %v", err)
			return
		}
	}
	up, err := leaveLedgerSQL("128_work_task_category_code.sql")
	if err != nil {
		log.Printf("128 category_code: %v", err)
		return
	}
	if _, err := db.Exec(up); err != nil {
		log.Printf("128 category_code apply: %v", err)
		return
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM work_category_128`).Scan(&n)
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration128Done, now, now)
	log.Printf("128 category_code: 업무 구분 %d건을 category_code 로 복사", n)
}
