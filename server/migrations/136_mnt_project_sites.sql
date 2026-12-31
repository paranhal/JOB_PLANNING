-- 95-294 사업별 점검 사이트·계약·가져오기 배치. 서버 시작 시 applyMntProjectSitesV136 이 같은 내용을 적용한다.
CREATE TABLE IF NOT EXISTS project_site_mnt_items (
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
-- 같은 사이트라도 사업이 다르면 따로 관리하므로 중복 판정에 사업을 넣는다.
ALTER TABLE maintenance_month_targets ADD COLUMN project_id TEXT NOT NULL DEFAULT '';
DROP INDEX IF EXISTS ux_mnt_visit_unique;
CREATE UNIQUE INDEX ux_mnt_visit_unique
  ON maintenance_visits(plan_id, visit_date, customer_id, COALESCE(product_type,''), COALESCE(project_id,''));
DROP INDEX IF EXISTS idx_maintenance_visit_dedup;
CREATE UNIQUE INDEX idx_maintenance_visit_dedup
  ON maintenance_visits(plan_id, visit_date, customer_id, ifnull(product_type,''), ifnull(round_no,1), ifnull(project_id,''));
DROP INDEX IF EXISTS uq_mnt_month_targets_active;
CREATE UNIQUE INDEX uq_mnt_month_targets_active
  ON maintenance_month_targets(plan_id, customer_id, slot_key, year, month, round_no, project_id)
  WHERE cancelled_at IS NULL OR cancelled_at = '';
