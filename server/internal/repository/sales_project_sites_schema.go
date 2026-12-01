package repository

import (
	"database/sql"
	"log"
	"time"
)

const settingMigration131Done = "migration_131_done"

// applySalesProjectSitesV131 95-236: 영업 사업 사이트 목록 테이블과 활동의 사이트 컬럼. 1회.
func applySalesProjectSitesV131(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration131Done).Scan(&done)
	if done != "" {
		return
	}
	if tableHasColumn(db, "sales_activities", "activity_id") && !tableHasColumn(db, "sales_activities", "site_customer_id") {
		if _, err := db.Exec(`ALTER TABLE sales_activities ADD COLUMN site_customer_id TEXT`); err != nil {
			log.Printf("131 sales_activities.site_customer_id: %v", err)
			return
		}
	}
	up, err := leaveLedgerSQL("131_sales_project_sites.sql")
	if err != nil {
		log.Printf("131 sales_project_sites: %v", err)
		return
	}
	if _, err := db.Exec(up); err != nil {
		log.Printf("131 sales_project_sites apply: %v", err)
		return
	}
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration131Done, now, now)
	log.Printf("131 sales_project_sites: 영업 사업 사이트 목록 테이블 생성")
}
