package repository

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"time"
)

func applyLeaveLedgerV107(db *sql.DB) {
	if db == nil {
		return
	}
	up, err := leaveLedgerSQL("107_leave_ledger.sql")
	if err != nil {
		log.Printf("107 leave_ledger: %v", err)
		return
	}
	if err := execWorkGroupSQLIgnoreDupCol(db, up); err != nil {
		log.Printf("107 leave_ledger apply: %v", err)
	}
	addNamedColumn(db, "employee_profiles", "leave_auto_enabled",
		`ALTER TABLE employee_profiles ADD COLUMN leave_auto_enabled INTEGER NOT NULL DEFAULT 0`)
	addNamedColumn(db, "leave_requests", "absence_consent",
		`ALTER TABLE leave_requests ADD COLUMN absence_consent INTEGER NOT NULL DEFAULT 0`)
	addNamedColumn(db, "leave_requests", "deduct_minutes",
		`ALTER TABLE leave_requests ADD COLUMN deduct_minutes INTEGER NOT NULL DEFAULT 0`)
	addNamedColumn(db, "leave_requests", "absence_minutes",
		`ALTER TABLE leave_requests ADD COLUMN absence_minutes INTEGER NOT NULL DEFAULT 0`)
}

func leaveLedgerSQL(name string) (string, error) {
	for _, p := range workGroupSQLPaths(name) {
		b, err := os.ReadFile(p)
		if err == nil && len(b) > 0 {
			return string(b), nil
		}
	}
	return "", fmt.Errorf("%s 없음", name)
}

const settingMigration134Done = "migration_134_done"

// applyLeaveAdvancesV134 95-277: 선사용(leave_advances)·수정 이력(leave_corrections)·신청서 shortage_mode/advance_minutes. 멱등.
func applyLeaveAdvancesV134(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration134Done).Scan(&done)
	if done != "" {
		return
	}
	up, err := leaveLedgerSQL("134_leave_advances.sql")
	if err != nil {
		log.Printf("134 leave_advances: %v", err)
		return
	}
	if err := execWorkGroupSQLIgnoreDupCol(db, up); err != nil {
		log.Printf("134 leave_advances apply: %v", err)
		return
	}
	addNamedColumn(db, "leave_requests", "shortage_mode",
		`ALTER TABLE leave_requests ADD COLUMN shortage_mode TEXT NOT NULL DEFAULT 'absence'`)
	addNamedColumn(db, "leave_requests", "advance_minutes",
		`ALTER TABLE leave_requests ADD COLUMN advance_minutes INTEGER NOT NULL DEFAULT 0`)
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration134Done, now, now)
	log.Printf("134 leave_advances: 선사용·수정 이력 테이블 생성")
}

const settingMigration135Done = "migration_135_done"

// applyLeaveCorrectionAdvanceV135 95-279: leave_corrections.advance_after_min. 멱등.
func applyLeaveCorrectionAdvanceV135(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration135Done).Scan(&done)
	if done != "" {
		return
	}
	addNamedColumn(db, "leave_corrections", "advance_after_min",
		`ALTER TABLE leave_corrections ADD COLUMN advance_after_min INTEGER NOT NULL DEFAULT 0`)
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration135Done, now, now)
}
