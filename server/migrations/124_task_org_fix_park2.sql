-- 95-243: 123 으로 O05 로 바로잡은 박노선 점검 업무 2건이 점검 동기화에 의해 다시 O01 로 되돌아갔다(동기화가 사이트·고객 조직으로 덮어씀).
-- 동기화 수정과 함께 한 번 더 O05 로 정정한다. 담당자 소속이 O05 이고 아직 O01 일 때만 바꾸며 전후를 task_org_fix_124 에 남긴다.
CREATE TABLE IF NOT EXISTS task_org_fix_124 (
  task_id TEXT PRIMARY KEY, before_org TEXT, after_org TEXT NOT NULL,
  applied_at TEXT NOT NULL DEFAULT (datetime('now','localtime')));

INSERT OR IGNORE INTO task_org_fix_124 (task_id, before_org, after_org)
SELECT t.task_id, t.org_id, 'O05' FROM work_tasks t
 WHERE t.task_id IN ('WT-3709','WT-3710') AND t.org_id='O01'
   AND EXISTS (SELECT 1 FROM users u WHERE u.org_id='O05' AND u.full_name=t.assignee AND COALESCE(u.is_active,1)=1);
UPDATE work_tasks SET org_id='O05', updated_at=datetime('now','localtime')
 WHERE task_id IN (SELECT task_id FROM task_org_fix_124) AND org_id='O01';
