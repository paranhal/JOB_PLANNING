-- 95-264 되돌리기. sales_activities.package_id / plan_id 컬럼은 SQLite 라서 남긴다(무해).
DROP INDEX IF EXISTS ix_sact_pkg;
DROP TABLE IF EXISTS sales_plan_sites;
DROP TABLE IF EXISTS sales_plans;
DROP TABLE IF EXISTS sales_packages;
DROP TABLE IF EXISTS sales_phases;
DELETE FROM app_settings WHERE setting_key='migration_133_done';
