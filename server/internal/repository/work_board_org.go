package repository

import (
	"strings"
	"time"

	"customer-support/internal/model"
)

func (r *WorkBoardRepo) ListBucketOnForOrg(bucket, date, mineUserID string, mineKeys []string, limit int, orgID string) ([]model.WorkListItem, error) {
	items, err := r.ListBucketOn(bucket, date, mineUserID, mineKeys, limit)
	if err != nil {
		return nil, err
	}
	return r.filterWorkListForOrg(items, orgID)
}

// ListUnifiedForOrg 95-284 §4.5: 전체 업무 목록을 보는 조직 기준으로 거른다(소속=보는 조직 또는 수행 조직=보는 조직).
// orgID 가 비었거나 OrgAll(비젼관리자·전사 보기)이면 전부 돌려준다.
func (r *WorkBoardRepo) ListUnifiedForOrg(mineUserID string, mineKeys []string, includeAllSales bool, from, to, orgID string) ([]model.WorkListItem, error) {
	items, err := r.ListUnified(mineUserID, mineKeys, includeAllSales, from, to)
	if err != nil {
		return nil, err
	}
	return r.filterWorkListForOrg(items, orgID)
}

func (r *WorkBoardRepo) filterWorkListForOrg(items []model.WorkListItem, orgID string) ([]model.WorkListItem, error) {
	out, err := r.keepItemsInOrg(items, orgID)
	if err != nil {
		return nil, err
	}
	r.maskForeignAssignees(out, orgID)
	return out, nil
}

// ListBucketOrg 95-265: 「팀 전체」 목록용. 개인(mine) 조회가 아니면(mineUserID·mineKeys 모두 비어 있으면)
// 업무의 조직과 담당자의 현재 소속 조직이 모두 orgID 와 같은 항목만 남긴다. orgID 가 비었거나 OrgAll 이면 전사(기존 동작).
// 개인 조회는 본인에게 온 타 조직 업무(공동 작업·배정, 95-225)를 그대로 보여 주므로 걸러내지 않는다.
func (r *WorkBoardRepo) ListBucketOrg(bucket, mineUserID string, mineKeys []string, orgID string, limit int) ([]model.WorkListItem, error) {
	items, err := r.ListBucketOn(bucket, time.Now().Format("2006-01-02"), mineUserID, mineKeys, 0)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(mineUserID) == "" && len(mineKeys) == 0 {
		if items, err = r.filterWorkListStrictOrg(items, orgID); err != nil {
			return nil, err
		}
	}
	return sortLimitWorkItems(items, limit), nil
}

// filterWorkListStrictOrg 업무 조직과 담당자 소속 조직이 모두 orgID 일 때만 통과시킨다. 하나라도 다른 조직이면 제외한다
// (담당자 표기를 지우지 않고 업무를 뺀다). 담당자가 비어 있으면 업무 조직만 본다. 사용자 미등록 이름만 있는 담당은 종전대로 둔다.
func (r *WorkBoardRepo) filterWorkListStrictOrg(items []model.WorkListItem, orgID string) ([]model.WorkListItem, error) {
	kept, err := r.keepItemsInOrg(items, orgID)
	if err != nil {
		return nil, err
	}
	orgID = strings.TrimSpace(orgID)
	if orgID == "" || orgID == OrgAll || len(kept) == 0 {
		return kept, nil
	}
	chk := NewAssigneeOrgChecker(r.db)
	out := make([]model.WorkListItem, 0, len(kept))
	for _, it := range kept {
		// 수집 단계(maskItemsOwnOrg, 95-215)가 타 조직 담당자 이름을 이미 비우고 AssigneeReassign 으로 표시해 둔다.
		// 팀 목록에서는 그 업무를 통째로 뺀다(전사 저장값·담당자 표기는 그대로).
		if it.AssigneeReassign || chk.AssigneeNeedsReassign(orgID, it.Assignee, false) {
			continue
		}
		out = append(out, it)
	}
	return out, nil
}

// keepItemsInOrg 항목 자신의 조직(업무·접수·점검의 조직)이 orgID 인 것만 남긴다. 담당자는 보지 않는다.
func (r *WorkBoardRepo) keepItemsInOrg(items []model.WorkListItem, orgID string) ([]model.WorkListItem, error) {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" || orgID == OrgAll || len(items) == 0 {
		return items, nil
	}
	var asIDs, visitIDs, taskIDs []string
	for _, it := range items {
		id := strings.TrimSpace(it.RefID)
		if id == "" {
			continue
		}
		switch it.Prefix {
		case model.WorkPrefixAS, model.WorkPrefixConfirm, model.WorkPrefixSupport:
			asIDs = append(asIDs, id)
		case model.WorkPrefixMaintenance:
			visitIDs = append(visitIDs, id)
		default:
			taskIDs = append(taskIDs, id)
		}
	}
	// 접수 org_id가 비면 고객 소속(레거시 INSERT)으로 본다. 방문 슬롯과 같은 COALESCE.
	asOK := r.orgIDSet(`SELECT ar.as_id FROM as_receipts ar
		LEFT JOIN customers c ON c.customer_id=ar.customer_id
		WHERE ar.as_id IN (`+placeholders(len(asIDs))+`)
		  AND (COALESCE(NULLIF(TRIM(ar.org_id),''), NULLIF(TRIM(c.org_id),''))=? OR ar.perform_org_id=?)`,
		append(iface(asIDs), orgID, orgID)...)
	// 95-222: 재방문·확인·지원 카드의 RefID 는 접수 번호가 아니라 하부업무(work_id)다. 접수 ID 로만 찾으면
	// 전부 탈락해 조직 칸반에서 사라지므로, 하부업무가 속한 접수의 조직으로도 판정한다.
	for id := range r.orgIDSet(`SELECT w.work_id FROM as_work_items w
		JOIN as_receipts ar ON ar.as_id=w.as_id
		LEFT JOIN customers c ON c.customer_id=ar.customer_id
		WHERE w.work_id IN (`+placeholders(len(asIDs))+`)
		  AND (COALESCE(NULLIF(TRIM(ar.org_id),''), NULLIF(TRIM(c.org_id),''))=? OR ar.perform_org_id=?)`,
		append(iface(asIDs), orgID, orgID)...) {
		asOK[id] = true
	}
	visitOK := r.orgIDSet(`SELECT mv.visit_id FROM maintenance_visits mv
		JOIN customers c ON c.customer_id=mv.customer_id
		LEFT JOIN maintenance_site_config cfg ON cfg.customer_id=mv.customer_id
		WHERE mv.visit_id IN (`+placeholders(len(visitIDs))+`)
		  AND (COALESCE(NULLIF(TRIM(cfg.org_id),''), NULLIF(TRIM(c.org_id),''))=? OR mv.perform_org_id=?)`,
		append(iface(visitIDs), orgID, orgID)...)
	taskOK := map[string]bool{}
	if len(taskIDs) > 0 {
		frag, extra := workTaskVisibleOrgSQL("t", orgID)
		q := `SELECT t.task_id FROM work_tasks t WHERE t.task_id IN (` + placeholders(len(taskIDs)) + `)` + frag
		taskOK = r.orgIDSet(q, append(iface(taskIDs), extra...)...)
	}
	out := make([]model.WorkListItem, 0, len(items))
	for _, it := range items {
		id := strings.TrimSpace(it.RefID)
		keep := false
		switch it.Prefix {
		case model.WorkPrefixAS, model.WorkPrefixConfirm, model.WorkPrefixSupport:
			keep = asOK[id]
		case model.WorkPrefixMaintenance:
			keep = visitOK[id]
		default:
			// 납품 시리얼 미입력은 work_tasks 가 아니다. 조직 필터로 지우면 §36.10 미계획함이 비게 된다.
			if it.Status == "serial" {
				keep = true
			} else {
				keep = taskOK[id]
			}
		}
		if keep {
			out = append(out, it)
		}
	}
	return out, nil
}

// maskForeignAssignees 95-215 규칙 O: 미완료 항목의 담당자가 이 조직 소속이 아니면 이름을 비우고
// AssigneeReassign 으로 표시한다(카드는 남긴다). 완료·취소는 실적 이력이라 그대로 둔다. 저장 데이터는 바꾸지 않는다.
func (r *WorkBoardRepo) maskForeignAssignees(items []model.WorkListItem, orgID string) {
	if r == nil || r.db == nil || len(items) == 0 {
		return
	}
	chk := NewAssigneeOrgChecker(r.db)
	for i := range items {
		done := items[i].Status == "done" || items[i].Status == "complete" || items[i].Status == "cancelled"
		if chk.AssigneeNeedsReassign(orgID, items[i].Assignee, done) {
			items[i].Assignee = ""
			items[i].AssigneeReassign = true
		}
	}
}

func placeholders(n int) string {
	if n <= 0 {
		return "NULL"
	}
	s := strings.Repeat("?,", n)
	return s[:len(s)-1]
}

func iface(ids []string) []interface{} {
	out := make([]interface{}, 0, len(ids))
	for _, id := range ids {
		out = append(out, id)
	}
	return out
}

func (r *WorkBoardRepo) orgIDSet(q string, args ...interface{}) map[string]bool {
	out := map[string]bool{}
	if r == nil || r.db == nil || strings.Contains(q, "IN (NULL)") {
		return out
	}
	rows, err := r.db.Query(q, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil && strings.TrimSpace(id) != "" {
			out[id] = true
		}
	}
	return out
}

// maskItemsOwnOrg 95-215 후속(규칙 O): 항목 자신의 조직 기준으로, 미완료 항목의 담당이 다른 조직 직원이면 이름을 비우고
// AssigneeReassign 을 켠다. 목록을 만드는 질의 5곳(AS·업무·점검·일반·작업)이 모두 이 함수를 거치므로 일정표·목록·회의·
// 요약·대시보드가 한 규칙을 쓴다. 완료·취소는 실적 이력이라 그대로 둔다. 표시용 복사본에만 적용되고 저장값은 바꾸지 않는다.
func (r *WorkBoardRepo) maskItemsOwnOrg(items []model.WorkListItem) {
	if r == nil || r.db == nil || len(items) == 0 {
		return
	}
	var chk *AssigneeOrgChecker
	for i := range items {
		it := &items[i]
		if strings.TrimSpace(it.Assignee) == "" || strings.TrimSpace(it.OrgID) == "" {
			continue
		}
		switch it.Status {
		case "done", "complete", "completed", "cancelled", "closed":
			continue
		}
		if chk == nil {
			chk = assigneeOrgSnap(r.db).chk // 1초 캐시: 한 요청에서 질의가 여러 번 불러도 쿼리는 한 번
		}
		if chk.AssigneeNeedsReassign(it.OrgID, it.Assignee, false) {
			it.Assignee = ""
			it.AssigneeReassign = true
		}
	}
}
