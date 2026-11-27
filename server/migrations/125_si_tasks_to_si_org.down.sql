-- 95-244 되돌리기: 이 마이그레이션이 바꾼 값만 이전으로 복원한다(그 사이 사용자가 다시 바꾼 건은 건드리지 않는다)
UPDATE work_tasks SET org_id=(SELECT b.before_value FROM si_task_move_125 b WHERE b.kind='task_org' AND b.ref_id=work_tasks.task_id)
 WHERE task_id IN (SELECT ref_id FROM si_task_move_125 b WHERE b.kind='task_org' AND b.after_value=work_tasks.org_id);
UPDATE work_tasks SET project_id=NULLIF((SELECT b.before_value FROM si_task_move_125 b WHERE b.kind='task_project' AND b.ref_id=work_tasks.task_id),'')
 WHERE task_id IN (SELECT ref_id FROM si_task_move_125 b WHERE b.kind='task_project' AND b.after_value=work_tasks.project_id);
UPDATE work_tasks SET activity_kind=NULLIF((SELECT b.before_value FROM si_task_move_125 b WHERE b.kind='task_activity' AND b.ref_id=work_tasks.task_id),'')
 WHERE task_id IN (SELECT ref_id FROM si_task_move_125 b WHERE b.kind='task_activity') AND COALESCE(activity_kind,'')='';
UPDATE maintenance_visits SET project_id=NULLIF((SELECT b.before_value FROM si_task_move_125 b WHERE b.kind='visit_project' AND b.ref_id=maintenance_visits.visit_id),'')
 WHERE visit_id IN (SELECT ref_id FROM si_task_move_125 b WHERE b.kind='visit_project' AND b.after_value=maintenance_visits.project_id);
UPDATE as_receipts SET org_id=(SELECT b.before_value FROM si_task_move_125 b WHERE b.kind='receipt_org' AND b.ref_id=as_receipts.as_id)
 WHERE as_id IN (SELECT ref_id FROM si_task_move_125 b WHERE b.kind='receipt_org' AND b.after_value=as_receipts.org_id);
DROP TABLE IF EXISTS si_task_move_125;
DELETE FROM app_settings WHERE setting_key='migration_125_done';
