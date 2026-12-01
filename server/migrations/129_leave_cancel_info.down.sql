-- 95-234 down: 취소 정보 컬럼은 SQLite 버전에 따라 DROP COLUMN 이 안 될 수 있어 값만 비운다. 문서 상태(cancelled)는 건드리지 않는다.
UPDATE leave_requests SET cancel_by=NULL, cancelled_at=NULL, cancel_kind=NULL;
UPDATE leave_policies SET half_am_end='13:00' WHERE half_am_end='14:00';
DELETE FROM app_settings WHERE setting_key='migration_129_done';
