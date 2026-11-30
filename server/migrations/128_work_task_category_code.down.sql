-- 95-224 down: category_code 값을 activity_kind 로 되돌리고(전환 뒤 새로 붙인 구분 포함) 인덱스·기록을 지운다.
-- 컬럼 자체는 SQLite 버전에 따라 DROP COLUMN 이 안 될 수 있어 남겨 둔다(값만 비운다).
UPDATE work_tasks SET activity_kind=category_code WHERE TRIM(COALESCE(category_code,''))<>'';
UPDATE work_tasks SET category_code=NULL;
DROP INDEX IF EXISTS idx_work_tasks_category;
DROP TABLE IF EXISTS work_category_128;
DELETE FROM app_settings WHERE setting_key='migration_128_done';
