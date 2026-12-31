package repository

import (
	"database/sql"
	"log"
	"strings"
)

// applyMntProjectSitesV136 migrations/136 과 같은 내용. 매 시작마다 불러도 안전하다.
// 부록 B·082 가 시작 때 옛 유니크 인덱스를 같은 이름으로 만들 수 있어, 정의에 사업이 없으면 다시 만든다.
func applyMntProjectSitesV136(db *sql.DB) {
	if db == nil {
		return
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS project_site_mnt_items (
  id              TEXT PRIMARY KEY,
  project_site_id TEXT NOT NULL REFERENCES project_sites(id) ON DELETE CASCADE,
  product_type    TEXT NOT NULL DEFAULT '',
  is_active       INTEGER NOT NULL DEFAULT 1,
  source          TEXT NOT NULL DEFAULT '',
  batch_id        TEXT NOT NULL DEFAULT '',
  created_at      TEXT NOT NULL DEFAULT '',
  created_by      TEXT NOT NULL DEFAULT '',
  UNIQUE (project_site_id, product_type)
);
CREATE TABLE IF NOT EXISTS project_site_contracts (
  id              TEXT PRIMARY KEY,
  project_site_id TEXT NOT NULL REFERENCES project_sites(id) ON DELETE CASCADE,
  contract_no     TEXT NOT NULL DEFAULT '',
  start_date      TEXT NOT NULL DEFAULT '',
  end_date        TEXT NOT NULL DEFAULT '',
  amount          INTEGER NOT NULL DEFAULT 0,
  vat_included    INTEGER NOT NULL DEFAULT 0,
  contact_name    TEXT NOT NULL DEFAULT '',
  contact_phone   TEXT NOT NULL DEFAULT '',
  note            TEXT NOT NULL DEFAULT '',
  org_id          TEXT NOT NULL,
  created_at      TEXT NOT NULL DEFAULT '',
  created_by      TEXT NOT NULL DEFAULT '',
  updated_at      TEXT NOT NULL DEFAULT '',
  CHECK (start_date = '' OR end_date = '' OR end_date >= start_date)
);
CREATE INDEX IF NOT EXISTS idx_psc_site ON project_site_contracts(project_site_id);
CREATE TABLE IF NOT EXISTS mnt_import_batches (
  id              TEXT PRIMARY KEY,
  org_id          TEXT NOT NULL,
  dest_project_id TEXT NOT NULL,
  source          TEXT NOT NULL DEFAULT '',
  file_name       TEXT NOT NULL DEFAULT '',
  added           INTEGER NOT NULL DEFAULT 0,
  skipped_json    TEXT NOT NULL DEFAULT '',
  by_user         TEXT NOT NULL DEFAULT '',
  at              TEXT NOT NULL DEFAULT ''
);
`); err != nil {
		log.Printf("136 tables: %v", err)
		return
	}
	addNamedColumn(db, "maintenance_month_targets", "project_id",
		`ALTER TABLE maintenance_month_targets ADD COLUMN project_id TEXT NOT NULL DEFAULT ''`)
	for _, ix := range []struct{ name, ddl string }{
		{"ux_mnt_visit_unique", `CREATE UNIQUE INDEX ux_mnt_visit_unique
			ON maintenance_visits(plan_id, visit_date, customer_id, COALESCE(product_type,''), COALESCE(project_id,''))`},
		{"idx_maintenance_visit_dedup", `CREATE UNIQUE INDEX idx_maintenance_visit_dedup
			ON maintenance_visits(plan_id, visit_date, customer_id, ifnull(product_type,''), ifnull(round_no,1), ifnull(project_id,''))`},
		{"uq_mnt_month_targets_active", `CREATE UNIQUE INDEX uq_mnt_month_targets_active
			ON maintenance_month_targets(plan_id, customer_id, slot_key, year, month, round_no, project_id)
			WHERE cancelled_at IS NULL OR cancelled_at = ''`},
	} {
		var cur string
		_ = db.QueryRow(`SELECT COALESCE(sql,'') FROM sqlite_master WHERE type='index' AND name=?`, ix.name).Scan(&cur)
		if strings.Contains(cur, "project_id") {
			continue
		}
		tx, err := db.Begin()
		if err != nil {
			log.Printf("136 index %s: %v", ix.name, err)
			continue
		}
		if _, err = tx.Exec(`DROP INDEX IF EXISTS ` + ix.name); err == nil {
			_, err = tx.Exec(ix.ddl)
		}
		if err != nil {
			_ = tx.Rollback()
			log.Printf("136 index %s: %v", ix.name, err)
			continue
		}
		if err := tx.Commit(); err != nil {
			log.Printf("136 index %s: %v", ix.name, err)
		}
	}
}
