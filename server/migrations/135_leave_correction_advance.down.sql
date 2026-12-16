-- 95-279 down: SQLite 는 컬럼 삭제가 번거로워 값만 0 으로 되돌린다.
UPDATE leave_corrections SET advance_after_min=0;
DELETE FROM app_settings WHERE setting_key='migration_135_done';
