-- 95-244: SI사업팀(O03) 직원이 맡은 점검·AS 업무 15건이 도서관사업팀(O01) 소속으로 들어가 있었다(사용자 확정: 모두 SI사업팀 업무).
--  ① 업무 소속 O01 → O03, ② AS 접수 3건의 소속 O01 → O03,
--  ③ 사업이 없거나 도서관의 시험 사업(WP-005)인 업무·방문은 SI사업팀 사업 WP-020 으로 연결(업무 구분은 해제).
-- 대상은 아래 ID 중 아직 O01 이고 담당자가 O03 소속인 건만. 전후는 si_task_move_125 에 남긴다(되돌리기용).
CREATE TABLE IF NOT EXISTS si_task_move_125 (
  kind TEXT NOT NULL, ref_id TEXT NOT NULL, before_value TEXT, after_value TEXT,
  applied_at TEXT NOT NULL DEFAULT (datetime('now','localtime')), PRIMARY KEY (kind, ref_id));

INSERT OR IGNORE INTO si_task_move_125 (kind, ref_id, before_value, after_value)
SELECT 'task_org', t.task_id, t.org_id, 'O03' FROM work_tasks t
 WHERE t.task_id IN ('WT-3304','WT-930','WT-929','WT-931','WT-932','WT-951','WT-952','WT-3352','WT-3356','WT-3358','WT-3364','WT-3367','WT-3369','WT-3371','WT-3343')
   AND t.org_id='O01'
   AND EXISTS (SELECT 1 FROM users u WHERE u.user_id=t.assignee_user_id AND u.org_id='O03');

INSERT OR IGNORE INTO si_task_move_125 (kind, ref_id, before_value, after_value)
SELECT 'task_project', t.task_id, COALESCE(t.project_id,''), 'WP-020' FROM work_tasks t
 WHERE t.task_id IN (SELECT ref_id FROM si_task_move_125 WHERE kind='task_org')
   AND COALESCE(NULLIF(TRIM(t.project_id),''),'WP-005')='WP-005'
   AND EXISTS (SELECT 1 FROM work_projects p WHERE p.project_id='WP-020');
INSERT OR IGNORE INTO si_task_move_125 (kind, ref_id, before_value, after_value)
SELECT 'task_activity', t.task_id, COALESCE(t.activity_kind,''), '' FROM work_tasks t
 WHERE t.task_id IN (SELECT ref_id FROM si_task_move_125 WHERE kind='task_project') AND COALESCE(TRIM(t.activity_kind),'')<>'';
INSERT OR IGNORE INTO si_task_move_125 (kind, ref_id, before_value, after_value)
SELECT 'visit_project', v.visit_id, COALESCE(v.project_id,''), 'WP-020' FROM work_tasks t
  JOIN maintenance_visits v ON t.source_type='maintenance' AND t.source_id=v.visit_id
 WHERE t.task_id IN (SELECT ref_id FROM si_task_move_125 WHERE kind='task_project')
   AND COALESCE(NULLIF(TRIM(v.project_id),''),'WP-005')='WP-005';
INSERT OR IGNORE INTO si_task_move_125 (kind, ref_id, before_value, after_value)
SELECT 'receipt_org', ar.as_id, ar.org_id, 'O03' FROM work_tasks t
  JOIN as_receipts ar ON t.source_type='as' AND (ar.as_id=t.source_id OR ar.as_number=t.source_id)
 WHERE t.task_id IN (SELECT ref_id FROM si_task_move_125 WHERE kind='task_org') AND ar.org_id='O01';

UPDATE as_receipts SET org_id='O03' WHERE as_id IN (SELECT ref_id FROM si_task_move_125 WHERE kind='receipt_org') AND org_id='O01';
UPDATE maintenance_visits SET project_id='WP-020' WHERE visit_id IN (SELECT ref_id FROM si_task_move_125 WHERE kind='visit_project');
UPDATE work_tasks SET project_id='WP-020', activity_kind=NULL, updated_at=datetime('now','localtime')
 WHERE task_id IN (SELECT ref_id FROM si_task_move_125 WHERE kind='task_project');
UPDATE work_tasks SET org_id='O03', updated_at=datetime('now','localtime')
 WHERE task_id IN (SELECT ref_id FROM si_task_move_125 WHERE kind='task_org') AND org_id='O01';
