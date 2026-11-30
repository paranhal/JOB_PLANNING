-- 95-224: 업무 구분을 work_tasks.category_code 로 옮긴다(codes.work_category 의 code_value 와 같은 키).
-- 기존 work_tasks.activity_kind 값은 category_code 로 복사하고, 복사한 업무 목록을 work_category_128 에 남긴다.
-- (컬럼 추가는 적용기가 이미 있는지 확인한 뒤 실행한다.) 멱등.
CREATE INDEX IF NOT EXISTS idx_work_tasks_category ON work_tasks(category_code);

CREATE TABLE IF NOT EXISTS work_category_128 (
  task_id TEXT PRIMARY KEY, activity_kind TEXT, category_code TEXT,
  applied_at TEXT NOT NULL DEFAULT (datetime('now','localtime')));

INSERT OR IGNORE INTO work_category_128 (task_id, activity_kind, category_code)
SELECT task_id, TRIM(activity_kind), TRIM(activity_kind)
  FROM work_tasks
 WHERE TRIM(COALESCE(activity_kind,''))<>'' AND TRIM(COALESCE(category_code,''))='';

UPDATE work_tasks SET category_code=TRIM(activity_kind)
 WHERE task_id IN (SELECT task_id FROM work_category_128)
   AND TRIM(COALESCE(category_code,''))='';
