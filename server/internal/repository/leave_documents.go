package repository

import (
	"database/sql"
	"log"
	"time"
)

const settingMigration130Done = "migration_130_done"

// applyLeaveDocumentsV130 95-235: 근태허가원 HWPX 보관 기록(leave_documents) 테이블을 만든다. 1회.
func applyLeaveDocumentsV130(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration130Done).Scan(&done)
	if done != "" {
		return
	}
	up, err := leaveLedgerSQL("130_leave_documents.sql")
	if err != nil {
		log.Printf("130 leave_documents: %v", err)
		return
	}
	if _, err := db.Exec(up); err != nil {
		log.Printf("130 leave_documents apply: %v", err)
		return
	}
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration130Done, now, now)
	log.Printf("130 leave_documents: 근태허가원 보관 테이블 생성")
}
