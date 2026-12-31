DROP INDEX IF EXISTS uq_mnt_month_targets_active;
CREATE UNIQUE INDEX uq_mnt_month_targets_active
  ON maintenance_month_targets(plan_id, customer_id, slot_key, year, month, round_no)
  WHERE cancelled_at IS NULL OR cancelled_at = '';
DROP INDEX IF EXISTS ux_mnt_visit_unique;
CREATE UNIQUE INDEX ux_mnt_visit_unique
  ON maintenance_visits(plan_id, visit_date, customer_id, COALESCE(product_type,''));
DROP INDEX IF EXISTS idx_maintenance_visit_dedup;
CREATE UNIQUE INDEX idx_maintenance_visit_dedup
  ON maintenance_visits(plan_id, visit_date, customer_id, ifnull(product_type,''), ifnull(round_no,1));
DROP TABLE IF EXISTS mnt_import_batches;
DROP TABLE IF EXISTS project_site_contracts;
DROP TABLE IF EXISTS project_site_mnt_items;
