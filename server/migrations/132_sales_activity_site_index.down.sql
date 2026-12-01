-- 95-258 down: 인덱스만 지운다(데이터 변경 없음).
DROP INDEX IF EXISTS ix_sa_site;
DELETE FROM app_settings WHERE setting_key='migration_132_done';
