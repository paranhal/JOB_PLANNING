-- 95-277 down: 선사용·수정 이력 테이블과 신청서 컬럼 값을 되돌린다(컬럼 자체는 SQLite 제약상 남긴다).
DROP INDEX IF EXISTS idx_leave_corr_user;
DROP TABLE IF EXISTS leave_corrections;
DROP INDEX IF EXISTS idx_leave_adv_req;
DROP INDEX IF EXISTS idx_leave_adv_user;
DROP TABLE IF EXISTS leave_advances;
UPDATE leave_requests SET shortage_mode='absence', advance_minutes=0;
DELETE FROM app_settings WHERE setting_key='migration_134_done';

DROP TRIGGER IF EXISTS trg_leave_grants_no_upd;
CREATE TRIGGER trg_leave_grants_no_upd BEFORE UPDATE ON leave_grants
BEGIN SELECT RAISE(ABORT, 'leave_grants append-only'); END;
