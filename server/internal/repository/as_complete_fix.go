package repository

import (
	"database/sql"
	"log"
	"time"
)

const settingMigration127Done = "migration_127_done"

// applyASCompleteFixV127 95-244: SI사업팀(O03) 직원이 맡은 점검·AS 업무 15건을 SI사업팀 소속·사업으로 옮긴다. 한 번만 실행한다.
func applyASCompleteFixV127(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration127Done).Scan(&done)
	if done != "" {
		return
	}
	up, err := leaveLedgerSQL("127_as_complete_date_fix.sql")
	if err != nil {
		log.Printf("127 as_complete_fix: %v", err)
		return
	}
	if _, err := db.Exec(up); err != nil {
		log.Printf("127 as_complete_fix apply: %v", err)
		return
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM as_complete_fix_127`).Scan(&n)
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration127Done, now, now)
	log.Printf("127 as_complete_fix: AS 완료일 %d건 정정", n)
}
