UPDATE work_tasks SET org_id=(SELECT b.before_org FROM task_org_fix_124 b WHERE b.task_id=work_tasks.task_id)
 WHERE task_id IN (SELECT task_id FROM task_org_fix_124 b WHERE b.after_org=work_tasks.org_id);
DROP TABLE IF EXISTS task_org_fix_124;
DELETE FROM app_settings WHERE setting_key='migration_124_done';
