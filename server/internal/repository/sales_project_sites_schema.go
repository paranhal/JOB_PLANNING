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

const settingMigration132Done = "migration_132_done"

// applySalesActivitySiteIndexV132 95-258: sales_activities(sales_id, site_customer_id, activity_method) 인덱스. 1회.
// site_customer_id 컬럼은 131 에서 만들어진 뒤여야 한다.
func applySalesActivitySiteIndexV132(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration132Done).Scan(&done)
	if done != "" {
		return
	}
	if !tableHasColumn(db, "sales_activities", "site_customer_id") {
		return // 131 이 먼저다. 다음 기동에서 다시 시도한다.
	}
	up, err := leaveLedgerSQL("132_sales_activity_site_index.sql")
	if err != nil {
		log.Printf("132 sales_activity_site_index: %v", err)
		return
	}
	if _, err := db.Exec(up); err != nil {
		log.Printf("132 sales_activity_site_index apply: %v", err)
		return
	}
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration132Done, now, now)
	log.Printf("132 sales_activity_site_index: 사이트별 방문 집계 인덱스 생성")
}

const settingMigration133Done = "migration_133_done"

// applySalesStructureV133 95-264: 영업 수행 구조 테이블 4개와 활동의 package_id·plan_id 컬럼. 1회.
// 131 보다 먼저 실행돼도 안전하다(두 컬럼은 site_customer_id 와 무관). sales_activities 가 아직 없으면 다음 기동에서 다시 시도한다.
func applySalesStructureV133(db *sql.DB) {
	if db == nil {
		return
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, settingMigration133Done).Scan(&done)
	if done != "" {
		return
	}
	if !tableHasColumn(db, "sales_activities", "activity_id") {
		return
	}
	for _, col := range []string{"package_id", "plan_id"} {
		if tableHasColumn(db, "sales_activities", col) {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE sales_activities ADD COLUMN ` + col + ` TEXT`); err != nil {
			log.Printf("133 sales_activities.%s: %v", col, err)
			return
		}
	}
	up, err := leaveLedgerSQL("133_sales_structure.sql")
	if err != nil {
		log.Printf("133 sales_structure: %v", err)
		return
	}
	if _, err := db.Exec(up); err != nil {
		log.Printf("133 sales_structure apply: %v", err)
		return
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS ix_sact_pkg ON sales_activities(package_id)`); err != nil {
		log.Printf("133 ix_sact_pkg: %v", err)
		return
	}
	now := time.Now().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,?)`, settingMigration133Done, now, now)
	log.Printf("133 sales_structure: 영업 수행 구조 테이블 생성")
}
