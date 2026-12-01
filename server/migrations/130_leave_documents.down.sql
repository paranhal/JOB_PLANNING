-- 95-235 down: 문서 기록 테이블을 지운다. 저장된 파일(data/leave_docs)은 지우지 않는다(수동 정리).
DROP INDEX IF EXISTS idx_leave_documents_status;
DROP TABLE IF EXISTS leave_documents;
DELETE FROM app_settings WHERE setting_key='migration_130_done';
