-- 95-264: 영업 「수행 구조」(단계 › 하부 업무 › 작업 계획). 멱등.
-- sales_activities.package_id / plan_id 컬럼은 Go apply 가 없을 때만 추가한다(SQLite ADD COLUMN 은 IF NOT EXISTS 가 없다).
CREATE TABLE IF NOT EXISTS sales_phases (
  phase_id     TEXT PRIMARY KEY,
  sales_id     TEXT NOT NULL,
  name         TEXT NOT NULL,
  sort_order   INTEGER NOT NULL DEFAULT 0,
  weight       INTEGER NOT NULL DEFAULT 1 CHECK (weight BETWEEN 1 AND 100),
  plan_start   TEXT NOT NULL DEFAULT '',
  plan_end     TEXT NOT NULL DEFAULT '',
  status       TEXT NOT NULL DEFAULT 'auto' CHECK (status IN ('auto','done','hold')),
  note         TEXT NOT NULL DEFAULT '',
  created_by   TEXT NOT NULL DEFAULT '',
  created_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS ix_sphase_sales ON sales_phases(sales_id, sort_order);

CREATE TABLE IF NOT EXISTS sales_packages (
  package_id   TEXT PRIMARY KEY,
  phase_id     TEXT NOT NULL,
  sales_id     TEXT NOT NULL,
  name         TEXT NOT NULL,
  sort_order   INTEGER NOT NULL DEFAULT 0,
  weight       INTEGER NOT NULL DEFAULT 1 CHECK (weight BETWEEN 1 AND 100),
  track_mode   TEXT NOT NULL DEFAULT 'task' CHECK (track_mode IN ('task','site')),
  due_date     TEXT NOT NULL DEFAULT '',
  assignee_uid TEXT NOT NULL DEFAULT '',
  status       TEXT NOT NULL DEFAULT 'auto' CHECK (status IN ('auto','done','hold')),
  done_date    TEXT NOT NULL DEFAULT '',
  next_note    TEXT NOT NULL DEFAULT '',
  created_by   TEXT NOT NULL DEFAULT '',
  created_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS ix_spkg_phase ON sales_packages(phase_id, sort_order);
CREATE INDEX IF NOT EXISTS ix_spkg_sales ON sales_packages(sales_id);

CREATE TABLE IF NOT EXISTS sales_plans (
  plan_id      TEXT PRIMARY KEY,
  package_id   TEXT NOT NULL,
  sales_id     TEXT NOT NULL,
  name         TEXT NOT NULL,
  due_date     TEXT NOT NULL DEFAULT '',
  sort_order   INTEGER NOT NULL DEFAULT 0,
  created_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS ix_splan_pkg ON sales_plans(package_id, sort_order);

CREATE TABLE IF NOT EXISTS sales_plan_sites (
  plan_id      TEXT NOT NULL,
  customer_id  TEXT NOT NULL,
  PRIMARY KEY (plan_id, customer_id)
);
CREATE INDEX IF NOT EXISTS ix_splansite_cust ON sales_plan_sites(customer_id);
