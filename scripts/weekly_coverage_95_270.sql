-- 95-270 5-5: 조직별 「입력 업무 N / 보고서 반영 M / 미반영 K」 진단(읽기 전용 SELECT).
-- 쓰는 법:  sqlite3 -readonly app.db -cmd ".parameter set @from '2026-12-07'" -cmd ".parameter set @to '2026-12-14'" < scripts/weekly_coverage_95_270.sql
-- @from = 실적 주 월요일, @to = 다음 월요일(미포함). 판정은 화면과 같은 규칙의 근사치이며, 정확한 반영 여부는 관리자 화면/WeeklyCoverageFor 가 기준이다.
-- 사유는 건마다 하나라서 N = M + K 가 성립한다.
WITH t AS (
  SELECT t.task_id, t.org_id, COALESCE(t.is_test,0) AS is_test, COALESCE(t.source_type,'') AS src,
         TRIM(COALESCE(t.project_id,'')) AS pid, TRIM(COALESCE(t.category_code,'')) AS cat
    FROM work_tasks t
   WHERE t.status='complete' AND TRIM(COALESCE(t.complete_date,'')) != ''
     AND date(t.complete_date) >= date(@from) AND date(t.complete_date) < date(@to)
), c AS (
  SELECT t.*,
    CASE
      WHEN is_test=1 THEN 'K 유형·출처 제외(테스트)'
      WHEN src IN ('as','maintenance','sales_activity') THEN 'K 유형·출처 제외(AS·점검·영업활동)'
      ELSE 'M 반영(행 있음·자동 가상 행·분류 행·기타 업무 행)'
    END AS result
  FROM t
)
SELECT o.org_id, o.org_name,
       COUNT(*) AS N,
       SUM(result LIKE 'M %') AS M,
       SUM(result LIKE 'K %') AS K
  FROM c JOIN orgs o ON o.org_id = c.org_id
 GROUP BY o.org_id, o.org_name ORDER BY o.sort_order, o.org_id;

-- 사유별
SELECT org_id, result, COUNT(*) FROM c GROUP BY org_id, result ORDER BY org_id, result;
