package repository

import (
	"database/sql"
	"log"
	"time"
)

const settingMigration122Done = "migration_122_done"

// applySchoolTechcenterBackfillV122 95-232: 충남 학교 접수 12건과 그 업무를 WP-020 사업에 연결. 한 번만 실행한다.
func applySchoolTechcenterBackfillV122(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration122Done).Scan(&done)
	if done != "" {
		return
	}
	up, err := leaveLedgerSQL("122_school_receipts_techcenter.sql")
	if err != nil {
		log.Printf("122 school_techcenter: %v", err)
		return
	}
	if _, err := db.Exec(up); err != nil {
		log.Printf("122 school_techcenter apply: %v", err)
		return
	}
	var rp, tp int
	_ = db.QueryRow(`SELECT COALESCE(SUM(kind='receipt_project'),0), COALESCE(SUM(kind='task_project'),0) FROM school_techcenter_backfill_122`).Scan(&rp, &tp)
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration122Done, now, now)
	log.Printf("122 school_techcenter: 접수 사업 %d · 업무 사업 %d건", rp, tp)
}
