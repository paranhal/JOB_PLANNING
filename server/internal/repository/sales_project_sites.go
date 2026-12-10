package repository

import (
	"fmt"
	"strings"

	"customer-support/internal/model"

	"github.com/google/uuid"
)

// 95-236: 영업 사업의 대상 사이트 목록과 방문 진행.
// 방문 완료는 sales_activities(활동 방법=방문, site_customer_id=사이트)에서 계산한다.

func uniqueSiteIDs(ids []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// AddSalesSites 사업에 사이트를 추가한다. 이미 등록된 사이트는 건너뛰고 건수를 따로 돌려준다.
// 95-258: 상한을 두지 않는다. 한 트랜잭션으로 저장하며, 존재하지 않거나 비활성인 고객이 하나라도 있으면 전부 거부한다.
func (r *SalesRepo) AddSalesSites(salesID string, customerIDs []string, by string) (added, skipped int, err error) {
	salesID = strings.TrimSpace(salesID)
	ids := uniqueSiteIDs(customerIDs)
	if salesID == "" || len(ids) == 0 {
		return 0, 0, nil
	}
	var n int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM sales_projects WHERE sales_id=?`, salesID).Scan(&n); err != nil || n == 0 {
		return 0, 0, fmt.Errorf("영업 사업을 찾을 수 없습니다")
	}
	have := map[string]bool{}
	rows, err := r.db.Query(`SELECT customer_id FROM sales_project_sites WHERE sales_id=?`, salesID)
	if err != nil {
		return 0, 0, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, 0, err
		}
		have[id] = true
	}
	rows.Close()
	maxOrder := 0
	_ = r.db.QueryRow(`SELECT COALESCE(MAX(sort_order),0) FROM sales_project_sites WHERE sales_id=?`, salesID).Scan(&maxOrder)
	var add []string
	for _, id := range ids {
		if have[id] {
			skipped++
			continue
		}
		add = append(add, id)
	}
	if err := r.assertSiteCustomers(add); err != nil {
		return 0, 0, err
	}
	tx, err := r.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT INTO sales_project_sites(id, sales_id, customer_id, sort_order, created_by) VALUES(?,?,?,?,?)`)
	if err != nil {
		return 0, 0, err
	}
	defer stmt.Close()
	for i, id := range add {
		if _, err := stmt.Exec("SPS-"+uuid.NewString(), salesID, id, maxOrder+i+1, by); err != nil {
			return 0, 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	if len(add) > 0 {
		logCreate(r.db, "sales_project_sites", "sales_id", salesID, fmt.Sprintf("사이트 %d곳 추가", len(add)))
	}
	return len(add), skipped, nil
}

// assertSiteCustomers ids 가 모두 존재하는 활성 고객인지 확인한다(500개씩 끊어 조회).
func (r *SalesRepo) assertSiteCustomers(ids []string) error {
	for start := 0; start < len(ids); start += 500 {
		end := start + 500
		if end > len(ids) {
			end = len(ids)
		}
		part := ids[start:end]
		args := make([]interface{}, len(part))
		for i, id := range part {
			args[i] = id
		}
		var n int
		if err := r.db.QueryRow(`SELECT COUNT(*) FROM customers WHERE is_active=1
			AND COALESCE(NULLIF(TRIM(party_kind),''),'customer') IN ('customer','partner','vendor','own')
			AND customer_id IN (`+placeholders(len(part))+`)`, args...).Scan(&n); err != nil {
			return err
		}
		if n != len(part) {
			return fmt.Errorf("사이트를 찾을 수 없습니다")
		}
	}
	return nil
}

// ListSalesSites 사업의 사이트와 방문 진행(활동에서 계산).
func (r *SalesRepo) ListSalesSites(salesID string) ([]model.SalesSite, error) {
	salesID = strings.TrimSpace(salesID)
	if salesID == "" {
		return nil, nil
	}
	rows, err := r.db.Query(`SELECT customer_id, excluded, excluded_reason FROM sales_project_sites WHERE sales_id=? ORDER BY sort_order, created_at, id`, salesID)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return nil, nil
		}
		return nil, err
	}
	var list []model.SalesSite
	var ids []string
	for rows.Next() {
		var s model.SalesSite
		var ex int
		if err := rows.Scan(&s.CustomerID, &ex, &s.ExcludedReason); err != nil {
			rows.Close()
			return nil, err
		}
		s.Excluded = ex != 0
		list = append(list, s)
		ids = append(ids, s.CustomerID)
	}
	rows.Close()
	if len(list) == 0 {
		return nil, nil
	}
	names, err := NewCustomerRepo(r.db).LookupByIDs(ids)
	if err != nil {
		return nil, err
	}
	visits := map[string]model.SalesSite{}
	vr, err := r.db.Query(`SELECT site_customer_id, COUNT(*), MIN(activity_date), MAX(activity_date)
		FROM sales_activities
		WHERE sales_id=? AND activity_method=? AND COALESCE(site_customer_id,'')<>''
		GROUP BY site_customer_id`, salesID, model.SalesActMethodVisit)
	if err != nil {
		return nil, err
	}
	for vr.Next() {
		var id string
		var v model.SalesSite
		if err := vr.Scan(&id, &v.VisitCount, &v.VisitedAt, &v.LastVisitAt); err != nil {
			vr.Close()
			return nil, err
		}
		visits[id] = v
	}
	vr.Close()
	for i := range list {
		if o, ok := names[list[i].CustomerID]; ok {
			list[i].Name, list[i].ParentName, list[i].Region = o.Name, o.ParentName, o.Region
		}
		if list[i].Name == "" {
			// 95-263: 고객이 삭제돼 정말 찾을 수 없을 때만 안내 문구. 번호는 CustomerID 로 따로 가진다.
			list[i].Name, list[i].NameMissing = model.SalesSiteNameMissing, true
		}
		if v, ok := visits[list[i].CustomerID]; ok && v.VisitCount > 0 {
			list[i].Visited, list[i].VisitCount = true, v.VisitCount
			list[i].VisitedAt, list[i].LastVisitAt = v.VisitedAt, v.LastVisitAt
		}
	}
	return list, nil
}

// SalesSiteProgressMap 여러 사업의 방문 진행을 한 번에 센다(사이트가 없는 사업은 맵에 없다).
func (r *SalesRepo) SalesSiteProgressMap(salesIDs []string) map[string]model.SalesSiteProgress {
	out := map[string]model.SalesSiteProgress{}
	ids := uniqueSiteIDs(salesIDs)
	for start := 0; start < len(ids); start += 400 {
		end := start + 400
		if end > len(ids) {
			end = len(ids)
		}
		part := ids[start:end]
		args := []interface{}{model.SalesActMethodVisit} // 서브쿼리의 방법 조건이 먼저 온다
		for _, id := range part {
			args = append(args, id)
		}
		rows, err := r.db.Query(`SELECT p.sales_id,
			SUM(CASE WHEN p.excluded=0 THEN 1 ELSE 0 END),
			SUM(CASE WHEN p.excluded=1 THEN 1 ELSE 0 END),
			SUM(CASE WHEN p.excluded=0 AND EXISTS (
				SELECT 1 FROM sales_activities a
				WHERE a.sales_id=p.sales_id AND a.site_customer_id=p.customer_id AND a.activity_method=?) THEN 1 ELSE 0 END)
			FROM sales_project_sites p WHERE p.sales_id IN (`+placeholders(len(part))+`) GROUP BY p.sales_id`, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var id string
			var pr model.SalesSiteProgress
			if rows.Scan(&id, &pr.Total, &pr.Excluded, &pr.Done) == nil {
				out[id] = pr
			}
		}
		rows.Close()
	}
	return out
}

// SetSalesSiteExcluded 사이트를 제외(사유 필수)하거나 되돌린다. 방문 기록이 있으면 제외할 수 없다.
func (r *SalesRepo) SetSalesSiteExcluded(salesID, customerID, reason string, excluded bool) error {
	salesID, customerID, reason = strings.TrimSpace(salesID), strings.TrimSpace(customerID), strings.TrimSpace(reason)
	if excluded {
		if len([]rune(reason)) < 2 {
			return fmt.Errorf("제외 사유를 입력하세요")
		}
		var n int
		_ = r.db.QueryRow(`SELECT COUNT(*) FROM sales_activities WHERE sales_id=? AND site_customer_id=? AND activity_method=?`,
			salesID, customerID, model.SalesActMethodVisit).Scan(&n)
		if n > 0 {
			return fmt.Errorf("방문 기록이 있는 사이트는 제외할 수 없습니다")
		}
	} else {
		reason = ""
	}
	flag := 0
	if excluded {
		flag = 1
	}
	res, err := r.db.Exec(`UPDATE sales_project_sites SET excluded=?, excluded_reason=? WHERE sales_id=? AND customer_id=?`, flag, reason, salesID, customerID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("사이트를 찾을 수 없습니다")
	}
	return nil
}

// RemoveSalesSite 사업에서 사이트를 뺀다. 방문 기록이 있으면 뺄 수 없다(제외로 처리).
func (r *SalesRepo) RemoveSalesSite(salesID, customerID string) error {
	salesID, customerID = strings.TrimSpace(salesID), strings.TrimSpace(customerID)
	var n int
	_ = r.db.QueryRow(`SELECT COUNT(*) FROM sales_activities WHERE sales_id=? AND site_customer_id=?`, salesID, customerID).Scan(&n)
	if n > 0 {
		return fmt.Errorf("활동에 연결된 사이트는 뺄 수 없습니다")
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM sales_project_sites WHERE sales_id=? AND customer_id=?`, salesID, customerID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("사이트를 찾을 수 없습니다")
	}
	// 95-264: 이 영업 건의 작업 계획에서도 이 사이트 연결을 정리한다.
	if _, err := tx.Exec(`DELETE FROM sales_plan_sites WHERE customer_id=? AND plan_id IN (SELECT plan_id FROM sales_plans WHERE sales_id=?)`, customerID, salesID); err != nil && !strings.Contains(err.Error(), "no such table") {
		return err
	}
	return tx.Commit()
}

// normalizeActivitySite 활동의 사이트를 정리한다. 방법이 방문이 아니면 비우고,
// 사업에 등록된(제외되지 않은) 사이트만 허용한다.
func (r *SalesRepo) normalizeActivitySite(a *model.SalesActivity) error {
	a.SiteCustomerID = strings.TrimSpace(a.SiteCustomerID)
	if a.SiteCustomerID == "" {
		return nil
	}
	if a.ActivityMethod != model.SalesActMethodVisit {
		a.SiteCustomerID = ""
		return nil
	}
	var ex int
	err := r.db.QueryRow(`SELECT excluded FROM sales_project_sites WHERE sales_id=? AND customer_id=?`, a.SalesID, a.SiteCustomerID).Scan(&ex)
	if err != nil {
		return fmt.Errorf("이 사업의 대상 사이트가 아닙니다")
	}
	if ex != 0 {
		return fmt.Errorf("제외된 사이트입니다. 제외를 해제한 뒤 방문을 기록하세요")
	}
	return nil
}
