-- 95-236: 영업 사업에 대상 사이트 목록을 두고, 방문 활동이 어느 사이트인지 기록한다. 멱등.
-- sales_activities.site_customer_id 컬럼은 Go apply 가 없을 때만 추가한다(SQLite ADD COLUMN 은 IF NOT EXISTS 가 없다).
CREATE TABLE IF NOT EXISTS sales_project_sites (
  id              TEXT PRIMARY KEY,
  sales_id        TEXT NOT NULL,
  customer_id     TEXT NOT NULL,
  sort_order      INTEGER NOT NULL DEFAULT 0,
  excluded        INTEGER NOT NULL DEFAULT 0 CHECK (excluded IN (0,1)),
  excluded_reason TEXT NOT NULL DEFAULT '',
  created_by      TEXT NOT NULL DEFAULT '',
  created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE (sales_id, customer_id)
);
CREATE INDEX IF NOT EXISTS ix_sps_sales ON sales_project_sites(sales_id, sort_order);
