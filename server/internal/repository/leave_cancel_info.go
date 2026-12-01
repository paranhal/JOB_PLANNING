package repository

import (
	"database/sql"
	"log"
	"time"
)

const settingMigration129Done = "migration_129_done"

// applyLeaveCancelInfoV129 95-234: leave_requests 에 취소 처리자·일시·종류 컬럼을 추가하고 반차 정책 기본값을 정정한다. 1회.
func applyLeaveCancelInfoV129(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration129Done).Scan(&done)
	if done != "" {
		return
	}
	for _, c := range []string{"cancel_by", "cancelled_at", "cancel_kind"} {
		if !tableHasColumn(db, "leave_requests", c) {
			if _, err := db.Exec(`ALTER TABLE leave_requests ADD COLUMN ` + c + ` TEXT`); err != nil {
				log.Printf("129 leave_requests.%s: %v", c, err)
				return
			}
		}
	}
	up, err := leaveLedgerSQL("129_leave_cancel_info.sql")
	if err != nil {
		log.Printf("129 leave_cancel_info: %v", err)
		return
	}
	if _, err := db.Exec(up); err != nil {
		log.Printf("129 leave_cancel_info apply: %v", err)
		return
	}
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration129Done, now, now)
	log.Printf("129 leave_cancel_info: 취소 정보 컬럼 추가·반차 정책 기본값 정정")
}
