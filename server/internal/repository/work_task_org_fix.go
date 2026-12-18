package repository

import (
	"database/sql"
	"log"
	"strings"
	"time"

	"customer-support/internal/model"
)

func applyWorkTaskOrgFromSourceV87(db *sql.DB) {
	if db == nil {
		return
	}
	n, byOrg, err := CorrectWorkTaskOrgFromSource(db)
	if err != nil {
		log.Printf("087 work_task org_id: %v", err)
		return
	}
	if n == 0 {
		log.Printf("087 work_task org_id: 보정 0건")
		return
	}
	log.Printf("087 work_task org_id: 보정 %d건 %v", n, byOrg)
}

// CorrectWorkTaskOrgFromSource AS·영업 출처의 work_tasks.org_id 를 원본(접수·사업) 조직에 맞춘다. 멱등. 점검 방문 업무는 제외(위 주석).
func CorrectWorkTaskOrgFromSource(db *sql.DB) (int, map[string]int, error) {
	if db == nil {
		return 0, nil, nil
	}
	if OrgSyncLocked(db) { // 95-284 §4.4: 잠금이면 기존 행을 고치지 않고 선택 대기에만 기록한다
		return recordSourceOrgMismatches(db)
	}
	before, err := countMismatchedSourceTaskOrgs(db)
	if err != nil {
		return 0, nil, err
	}
	if _, err := db.Exec(`
		UPDATE work_tasks
		   SET org_id = (
		        SELECT ar.org_id FROM as_receipts ar WHERE ar.as_id = work_tasks.source_id
		       )
		 WHERE source_type = ?
		   AND TRIM(COALESCE(source_id,'')) != ''
		   AND source_id IN (SELECT as_id FROM as_receipts)
		   AND TRIM(COALESCE(org_id,'')) != (
		        SELECT TRIM(COALESCE(ar.org_id,'')) FROM as_receipts ar WHERE ar.as_id = work_tasks.source_id
		       )`, model.WBSourceAS); err != nil {
		return 0, nil, err
	}
	// 95-244: 점검 방문 업무의 소속은 여기서 다시 정하지 않는다.
	// 예전에는 매번 서버를 켤 때 사이트·고객 조직으로 덮어써서, 담당자 조직으로 바로잡은 값이 배포 때마다 도서관사업팀으로 되돌아갔다.
	// 소속은 업무를 만들 때 담당자→점검계획→사이트 순으로 정하고(wb_mnt_sync.go maintenanceTaskOrg) 그 뒤에는 사용자가 바꾼 값을 따른다.
	if _, err := db.Exec(`
		UPDATE work_tasks
		   SET org_id = (
		        SELECT p.org_id
		          FROM sales_activities a
		          JOIN work_projects p ON p.project_id = a.sales_id
		         WHERE a.activity_id = work_tasks.source_id
		       )
		 WHERE source_type = ?
		   AND TRIM(COALESCE(source_id,'')) != ''
		   AND source_id IN (SELECT activity_id FROM sales_activities)
		   AND TRIM(COALESCE((
		        SELECT TRIM(COALESCE(p.org_id,''))
		          FROM sales_activities a
		          JOIN work_projects p ON p.project_id = a.sales_id
		         WHERE a.activity_id = work_tasks.source_id
		       ),'')) != ''
		   AND TRIM(COALESCE(org_id,'')) != (
		        SELECT TRIM(COALESCE(p.org_id,''))
		          FROM sales_activities a
		          JOIN work_projects p ON p.project_id = a.sales_id
		         WHERE a.activity_id = work_tasks.source_id
		       )`, model.WBSourceSalesActivity); err != nil && !strings.Contains(err.Error(), "no such table") {
		return 0, nil, err
	}
	after, err := countMismatchedSourceTaskOrgs(db)
	if err != nil {
		return 0, nil, err
	}
	n := 0
	byOrg := map[string]int{}
	for org, b := range before {
		a := after[org]
		d := b - a
		if d > 0 {
			byOrg[org] = d
			n += d
		}
	}
	return n, byOrg, nil
}

func countMismatchedSourceTaskOrgs(db *sql.DB) (map[string]int, error) {
	out := map[string]int{}
	rows, err := db.Query(`
		SELECT COALESCE(ar.org_id,''), COUNT(*)
		  FROM work_tasks t
		  JOIN as_receipts ar ON ar.as_id = t.source_id
		 WHERE t.source_type = ?
		   AND TRIM(COALESCE(t.org_id,'')) != TRIM(COALESCE(ar.org_id,''))
		 GROUP BY ar.org_id`, model.WBSourceAS)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return out, nil
		}
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var org string
		var n int
		if err := rows.Scan(&org, &n); err != nil {
			return nil, err
		}
		out[org] += n
	}
	return out, rows.Err()
}

// recordSourceOrgMismatches 원본(AS 접수·영업 사업)과 업무의 조직이 다른 건을 org_resolve_pending 에 한 번만 기록한다.
func recordSourceOrgMismatches(db *sql.DB) (int, map[string]int, error) {
	now := time.Now().Format("2006-01-02 15:04:05")
	total := 0
	byOrg := map[string]int{}
	for _, q := range []struct {
		src, sql string
		args     []any
	}{
		{"startup_as", `INSERT OR IGNORE INTO org_resolve_pending(entity_kind,entity_id,source,current_org,wanted_org,status,created_at)
			SELECT 'task', t.task_id, 'startup_as', TRIM(COALESCE(t.org_id,'')), TRIM(ar.org_id), 'open', ?
			  FROM work_tasks t JOIN as_receipts ar ON ar.as_id = t.source_id
			 WHERE t.source_type = ? AND TRIM(COALESCE(ar.org_id,'')) != ''
			   AND TRIM(COALESCE(t.org_id,'')) != TRIM(ar.org_id)`, []any{now, model.WBSourceAS}},
		{"startup_sales", `INSERT OR IGNORE INTO org_resolve_pending(entity_kind,entity_id,source,current_org,wanted_org,status,created_at)
			SELECT 'task', t.task_id, 'startup_sales', TRIM(COALESCE(t.org_id,'')), TRIM(p.org_id), 'open', ?
			  FROM work_tasks t
			  JOIN sales_activities a ON a.activity_id = t.source_id
			  JOIN work_projects p ON p.project_id = a.sales_id
			 WHERE t.source_type = ? AND TRIM(COALESCE(p.org_id,'')) != ''
			   AND TRIM(COALESCE(t.org_id,'')) != TRIM(p.org_id)`, []any{now, model.WBSourceSalesActivity}},
	} {
		res, err := db.Exec(q.sql, q.args...)
		if err != nil {
			if strings.Contains(err.Error(), "no such table") {
				continue
			}
			return total, byOrg, err
		}
		n, _ := res.RowsAffected()
		total += int(n)
		byOrg[q.src] += int(n)
	}
	return total, byOrg, nil
}
