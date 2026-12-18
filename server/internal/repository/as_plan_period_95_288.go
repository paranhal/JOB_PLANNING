package repository

import (
	"database/sql"
	"strings"
	"time"
)

// 95-288: AS 조치 화면의 「업무 기간(하루/여러 날)」. 시작일은 접수의 예정일(visit_scheduled_date)이 맞고,
// 여러 날의 종료일만 이 표에 둔다. 동기화(SyncASDailyTaskFromReceipt)가 일일업무 종료일을 예정일로 덮어쓰므로
// 종료일을 업무 쪽에만 저장하면 다음 동기화에서 사라진다. 표 생성만 하며 기존 행은 건드리지 않는다.

const settingMigration138Done = "migration_138_done"

func applyASPlanPeriodV138(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration138Done).Scan(&done)
	if done != "" {
		return
	}
	_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS as_plan_period (
		as_id      TEXT PRIMARY KEY,
		end_date   TEXT NOT NULL DEFAULT '',
		updated_at TEXT NOT NULL DEFAULT ''
	)`)
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration138Done, now, now)
}

// ASPlanEnd 여러 날 업무의 종료일. 하루 업무이거나 기록이 없으면 "".
func (r *WBRepo) ASPlanEnd(asID string) string {
	if r == nil || r.db == nil || strings.TrimSpace(asID) == "" {
		return ""
	}
	var end string
	_ = r.db.QueryRow(`SELECT end_date FROM as_plan_period WHERE as_id=?`, asID).Scan(&end)
	return strings.TrimSpace(end)
}

// SetASPlanEnd 종료일을 저장한다. end 가 비면(하루) 기록을 지운다.
func (r *WBRepo) SetASPlanEnd(asID, end string) error {
	if r == nil || r.db == nil || strings.TrimSpace(asID) == "" {
		return nil
	}
	end = strings.TrimSpace(end)
	if end == "" {
		_, err := r.db.Exec(`DELETE FROM as_plan_period WHERE as_id=?`, asID)
		return err
	}
	_, err := r.db.Exec(`INSERT INTO as_plan_period(as_id,end_date,updated_at) VALUES(?,?,?)
		ON CONFLICT(as_id) DO UPDATE SET end_date=excluded.end_date, updated_at=excluded.updated_at`,
		asID, end, time.Now().Format(time.RFC3339))
	return err
}

// planDue 일일업무 종료일: 예정일이 기본이고, 여러 날이면 저장된 종료일(예정일 이후일 때만).
func planDue(visit, end string) string {
	if visit != "" && end != "" && end > visit {
		return end
	}
	return visit
}
