package repository

import (
	"database/sql"
	"log"
	"time"
)

const settingMigration126Done = "migration_126_done"

// applySITaskMoveV126 95-244: 087 보정이 되돌린 점검 업무 소속(124·125 대상)을 다시 옮긴다. 한 번만 실행한다.
func applySITaskMoveV126(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration126Done).Scan(&done)
	if done != "" {
		return
	}
	up, err := leaveLedgerSQL("126_reapply_task_org.sql")
	if err != nil {
		log.Printf("126 reapply_task_org: %v", err)
		return
	}
	if _, err := db.Exec(up); err != nil {
		log.Printf("126 reapply_task_org apply: %v", err)
		return
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM work_tasks t WHERE t.task_id IN (SELECT task_id FROM task_org_fix_124 UNION SELECT ref_id FROM si_task_move_125 WHERE kind='task_org') AND t.org_id IN (SELECT after_org FROM task_org_fix_124 UNION SELECT after_value FROM si_task_move_125 WHERE kind='task_org')`).Scan(&n)
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration126Done, now, now)
	log.Printf("126 reapply_task_org: 점검·AS 업무 소속 %d건 확인", n)
}
