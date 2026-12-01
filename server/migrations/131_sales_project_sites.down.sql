-- 95-236 down: 사이트 목록 테이블을 지운다. sales_activities.site_customer_id 컬럼은 DROP COLUMN 이 안 될 수 있어 값만 비운다.
DROP INDEX IF EXISTS ix_sps_sales;
DROP TABLE IF EXISTS sales_project_sites;
UPDATE sales_activities SET site_customer_id=NULL WHERE site_customer_id IS NOT NULL;
DELETE FROM app_settings WHERE setting_key='migration_131_done';
