-- 95-242 되돌리기: 이 마이그레이션이 바꾼 건만 이전 조직으로 복원한다(그 사이 다른 값으로 바꾼 건은 건드리지 않는다)
UPDATE work_tasks SET org_id=(SELECT b.before_org FROM task_org_fix_123 b WHERE b.task_id=work_tasks.task_id)
 WHERE task_id IN (SELECT task_id FROM task_org_fix_123 b WHERE b.after_org=work_tasks.org_id);
DROP TABLE IF EXISTS task_org_fix_123;
DELETE FROM app_settings WHERE setting_key='migration_123_done';
