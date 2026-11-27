-- 95-244: 124·125 로 바로잡은 점검 업무 소속이 서버를 켤 때마다 도는 출처 보정(087)에 의해 O01 로 되돌아갔다.
-- 087 의 점검 업무 덮어쓰기를 없앴으므로, 로그(task_org_fix_124·si_task_move_125)의 대상 중 아직 이전 조직으로 남은 건만 다시 옮긴다.
UPDATE work_tasks SET org_id=(SELECT b.after_org FROM task_org_fix_124 b WHERE b.task_id=work_tasks.task_id), updated_at=datetime('now','localtime')
 WHERE task_id IN (SELECT task_id FROM task_org_fix_124 b WHERE b.before_org=work_tasks.org_id AND b.after_org<>work_tasks.org_id);
UPDATE work_tasks SET org_id=(SELECT b.after_value FROM si_task_move_125 b WHERE b.kind='task_org' AND b.ref_id=work_tasks.task_id), updated_at=datetime('now','localtime')
 WHERE task_id IN (SELECT ref_id FROM si_task_move_125 b WHERE b.kind='task_org' AND b.before_value=work_tasks.org_id AND b.after_value<>work_tasks.org_id);
