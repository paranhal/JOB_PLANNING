-- 95-232: 충남 학교 접수 12건 → 사업 WP-020(2026 충청남도교육청 테크센터 운영 사업) 연결(사용자 확정). 접수 + 그 접수의 업무.
-- 비어 있는 건만 채우고 덮어쓰지 않는다. 변경 전후는 school_techcenter_backfill_122 에 남긴다(되돌리기용).
CREATE TABLE IF NOT EXISTS school_techcenter_backfill_122 (
  kind TEXT NOT NULL, ref_id TEXT NOT NULL, before_value TEXT, after_value TEXT NOT NULL,
  applied_at TEXT NOT NULL DEFAULT (datetime('now','localtime')), PRIMARY KEY (kind, ref_id));

INSERT OR IGNORE INTO school_techcenter_backfill_122 (kind, ref_id, before_value, after_value)
SELECT 'receipt_project', ar.as_id, ar.project_id, 'WP-020' FROM as_receipts ar
 WHERE ar.as_number IN ('R2608-061','R2608-062','R2610-071','R2610-090','R2610-091','R2610-092','R2610-093','R2610-094','R2610-095','R2611-018','R2611-041','R2611-107')
   AND COALESCE(TRIM(ar.project_id),'')=''
   AND EXISTS (SELECT 1 FROM work_projects p WHERE p.project_id='WP-020');
UPDATE as_receipts SET project_id='WP-020' WHERE as_id IN (SELECT ref_id FROM school_techcenter_backfill_122 WHERE kind='receipt_project') AND COALESCE(TRIM(project_id),'')='';

INSERT OR IGNORE INTO school_techcenter_backfill_122 (kind, ref_id, before_value, after_value)
SELECT 'task_project', t.task_id, t.project_id, 'WP-020' FROM work_tasks t
 WHERE COALESCE(TRIM(t.project_id),'')='' AND (
       (t.source_type='as' AND t.source_id IN (SELECT ref_id FROM school_techcenter_backfill_122 WHERE kind='receipt_project'))
    OR (t.source_type='as_work' AND t.source_id IN (SELECT w.work_id FROM as_work_items w WHERE w.as_id IN (SELECT ref_id FROM school_techcenter_backfill_122 WHERE kind='receipt_project'))));
UPDATE work_tasks SET project_id='WP-020', activity_kind=NULL, updated_at=datetime('now','localtime')
 WHERE task_id IN (SELECT ref_id FROM school_techcenter_backfill_122 WHERE kind='task_project') AND COALESCE(TRIM(project_id),'')='';
