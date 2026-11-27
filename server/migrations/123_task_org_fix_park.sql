-- 95-242: 박노선(사업관리팀 O05)이 만든 공주시청 정기점검 업무 2건의 소속 조직 정정.
-- 업무 소속이 O01(도서관사업팀)로 잘못 들어가 도서관사업팀 주간 보고서에 보였다. 담당자·작성자 소속인 O05 로 바로잡는다.
-- 해당 건이 아직 O01 이고 담당자가 O05 소속일 때만 바꾸며, 변경 전후는 task_org_fix_123 에 남긴다.
CREATE TABLE IF NOT EXISTS task_org_fix_123 (
  task_id TEXT PRIMARY KEY, before_org TEXT, after_org TEXT NOT NULL,
  applied_at TEXT NOT NULL DEFAULT (datetime('now','localtime')));

INSERT OR IGNORE INTO task_org_fix_123 (task_id, before_org, after_org)
SELECT t.task_id, t.org_id, 'O05' FROM work_tasks t
 WHERE t.task_id IN ('WT-3709','WT-3710') AND t.org_id='O01'
   AND EXISTS (SELECT 1 FROM users u WHERE u.org_id='O05' AND u.full_name=t.assignee AND COALESCE(u.is_active,1)=1);
UPDATE work_tasks SET org_id='O05', updated_at=datetime('now','localtime')
 WHERE task_id IN (SELECT task_id FROM task_org_fix_123) AND org_id='O01';
