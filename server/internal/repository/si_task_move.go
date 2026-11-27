package repository

import (
	"database/sql"
	"log"
	"time"
)

const settingMigration125Done = "migration_125_done"

// applySITaskMoveV125 95-244: SI사업팀(O03) 직원이 맡은 점검·AS 업무 15건을 SI사업팀 소속·사업으로 옮긴다. 한 번만 실행한다.
func applySITaskMoveV125(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration125Done).Scan(&done)
	if done != "" {
		return
	}
	up, err := leaveLedgerSQL("125_si_tasks_to_si_org.sql")
	if err != nil {
		log.Printf("125 si_task_move: %v", err)
		return
	}
	if _, err := db.Exec(up); err != nil {
		log.Printf("125 si_task_move apply: %v", err)
		return
	}
	var tn, pn, rn int
	_ = db.QueryRow(`SELECT COALESCE(SUM(kind='task_org'),0), COALESCE(SUM(kind='task_project'),0), COALESCE(SUM(kind='receipt_org'),0) FROM si_task_move_125`).Scan(&tn, &pn, &rn)
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration125Done, now, now)
	log.Printf("125 si_task_move: 업무 소속 %d건 · 사업 연결 %d건 · AS 접수 소속 %d건", tn, pn, rn)
}
