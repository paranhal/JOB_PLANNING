package repository

import "strings"

// ClosedUnassignedAS 95-282: 완료·종료·취소인데 담당자가 빈 AS 한 건과 보정 제안.
type ClosedUnassignedAS struct {
	ASID, ASNumber, OrgName, Status string
	CompletedAt, CreatedAt          string
	ReceivedBy                      string
	LastWorker                      string // 마지막 조치 작업자(보정 제안 1순위)
	Suggested                       string // 제안 담당자: 마지막 조치 작업자 → 접수자
	Origin                          string
}

// ListClosedWithoutAssignee 완료·종료·취소 상태인데 assigned_to/assigned_user_id/작업그룹이 모두 빈 AS. 읽기 전용이다.
func (r *ASRepo) ListClosedWithoutAssignee(orgID string) ([]ClosedUnassignedAS, error) {
	where := `ar.status IN ('completed','closed','cancelled')
		AND TRIM(COALESCE(ar.assigned_to,''))='' AND TRIM(COALESCE(ar.assigned_user_id,''))=''
		AND TRIM(COALESCE(ar.work_group_id,''))=''`
	frag, args := mustOrgSQL("ar", orgIDOrAll(orgID))
	rows, err := r.db.Query(`SELECT ar.as_id, ar.as_number, COALESCE(c.org_name,''), ar.status,
			COALESCE(ar.complete_datetime,''), COALESCE(ar.created_at,''), COALESCE(ar.received_by,''), COALESCE(ar.data_origin,''),
			COALESCE((SELECT p.worker FROM as_processes p WHERE p.as_id=ar.as_id AND TRIM(COALESCE(p.worker,''))<>''
			          ORDER BY p.process_datetime DESC LIMIT 1),'')
		FROM as_receipts ar LEFT JOIN customers c ON c.customer_id=ar.customer_id
		WHERE `+where+frag+` ORDER BY ar.created_at DESC LIMIT 2000`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ClosedUnassignedAS
	for rows.Next() {
		var x ClosedUnassignedAS
		if err := rows.Scan(&x.ASID, &x.ASNumber, &x.OrgName, &x.Status, &x.CompletedAt, &x.CreatedAt, &x.ReceivedBy, &x.Origin, &x.LastWorker); err != nil {
			return nil, err
		}
		x.Suggested = strings.TrimSpace(x.LastWorker)
		if x.Suggested == "" {
			x.Suggested = strings.TrimSpace(x.ReceivedBy)
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
