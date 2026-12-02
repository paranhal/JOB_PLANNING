package repository

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"customer-support/internal/model"
)

// 95-258: 한 업무에 연결하는 사이트 수에 상한을 두지 않는다(AS 추가 사이트 20은 별개 규칙).

type WorkTaskSite struct {
	SiteID        string `json:"site_id"`
	CustomerID    string `json:"-"`
	SiteName      string `json:"site_name"`
	ParentName    string `json:"parent_name,omitempty"`
	Region        string `json:"region,omitempty"`
	Phone         string `json:"phone,omitempty"`
	OnProject     bool   `json:"on_project"`
	ProjectSiteID string `json:"-"`
}

func (r *WBRepo) ReplaceTaskSites(taskID string, siteIDs []string) error {
	return r.ReplaceTaskCustomers(taskID, "", siteIDs)
}

func (r *WBRepo) ReplaceTaskCustomers(taskID, projectID string, customerIDs []string) error {
	taskID = strings.TrimSpace(taskID)
	projectID = strings.TrimSpace(projectID)
	if taskID == "" {
		return fmt.Errorf("업무가 없습니다")
	}
	ids, err := uniqueCustomerIDs(customerIDs, false)
	if err != nil {
		return err
	}
	// 95-258: 사업 사이트 연결(project_site_id)을 한 번에 읽고, 삭제·입력을 한 트랜잭션으로 한다(수천 곳도 건별 커밋 없이).
	psIDs := map[string]string{}
	if projectID != "" {
		rows, err := r.db.Query(`SELECT customer_id, id FROM project_sites WHERE project_id=? AND is_active=1 AND status != 'excluded' ORDER BY sort_order, id`, projectID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var cid, psid string
			if err := rows.Scan(&cid, &psid); err != nil {
				rows.Close()
				return err
			}
			if _, ok := psIDs[cid]; !ok {
				psIDs[cid] = psid
			}
		}
		rows.Close()
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM work_task_sites WHERE task_id=?`, taskID); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO work_task_sites(task_id,customer_id,project_site_id) VALUES(?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, id := range ids {
		if _, err := stmt.Exec(taskID, id, emptyToNullStr(psIDs[id])); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func emptyToNullStr(s string) any {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return s
}

func uniqueCustomerIDs(ids []string, rejectDup bool) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if seen[id] {
			if rejectDup {
				return nil, fmt.Errorf("같은 기관을 중복 선택할 수 없습니다")
			}
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, nil
}

func (r *WBRepo) ListTaskSites(taskID string) ([]WorkTaskSite, error) {
	rows, err := r.db.Query(`
		SELECT w.customer_id, c.org_name, COALESCE(p.org_name,''),
		       COALESCE(NULLIF(TRIM(c.addr_sigungu),''), COALESCE(c.addr_sido,'')),
		       COALESCE(c.main_phone,''),
		       COALESCE(w.project_site_id,''),
		       CASE WHEN TRIM(COALESCE(t.project_id,'')) != '' AND EXISTS (
		         SELECT 1 FROM project_sites ps
		         WHERE ps.project_id=t.project_id AND ps.customer_id=w.customer_id
		           AND ps.is_active=1 AND ps.status != 'excluded'
		       ) THEN 1 ELSE 0 END
		FROM work_task_sites w
		JOIN customers c ON c.customer_id=w.customer_id
		LEFT JOIN customers p ON p.customer_id=c.parent_customer_id
		LEFT JOIN work_tasks t ON t.task_id=w.task_id
		WHERE w.task_id=?
		ORDER BY c.org_name`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkTaskSite
	for rows.Next() {
		var it WorkTaskSite
		var on int
		if err := rows.Scan(&it.CustomerID, &it.SiteName, &it.ParentName, &it.Region, &it.Phone, &it.ProjectSiteID, &on); err != nil {
			return nil, err
		}
		it.SiteID = it.CustomerID
		it.OnProject = on == 1
		out = append(out, it)
	}
	return out, rows.Err()
}

func (r *WBRepo) TaskSiteLinesByTaskIDs(ids []string) (map[string]string, error) {
	out := map[string]string{}
	var clean []string
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		clean = append(clean, id)
	}
	if r == nil || r.db == nil || len(clean) == 0 {
		return out, nil
	}
	ph := make([]string, len(clean))
	args := make([]interface{}, len(clean))
	for i, id := range clean {
		ph[i] = "?"
		args[i] = id
	}
	rows, err := r.db.Query(`
		SELECT w.task_id, c.org_name, COALESCE(p.org_name,'')
		FROM work_task_sites w
		JOIN customers c ON c.customer_id=w.customer_id
		LEFT JOIN customers p ON p.customer_id=c.parent_customer_id
		WHERE w.task_id IN (`+strings.Join(ph, ",")+`)
		ORDER BY w.task_id, c.org_name`, args...)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return out, nil
		}
		return nil, err
	}
	defer rows.Close()
	names := map[string][]string{}
	for rows.Next() {
		var taskID, name, parent string
		if err := rows.Scan(&taskID, &name, &parent); err != nil {
			return nil, err
		}
		names[taskID] = append(names[taskID], customerDisplayName(name, parent))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for id, list := range names {
		out[id] = model.FormatTaskSiteLine(list)
	}
	return out, nil
}

func (r *WBRepo) TaskSiteLine(taskID string) (string, error) {
	sites, err := r.ListTaskSites(taskID)
	if err != nil {
		return "", err
	}
	var names []string
	for _, s := range sites {
		names = append(names, customerDisplayName(s.SiteName, s.ParentName))
	}
	return model.FormatTaskSiteLine(names), nil
}

func customerDisplayName(name, parent string) string {
	name = strings.TrimSpace(name)
	parent = strings.TrimSpace(parent)
	if parent != "" {
		return name + "(" + parent + ")"
	}
	return name
}

func (r *WBRepo) ProjectOrgID(projectID string) (string, error) {
	var org string
	err := r.db.QueryRow(`SELECT TRIM(COALESCE(org_id,'')) FROM work_projects WHERE project_id=?`, projectID).Scan(&org)
	if err != nil {
		return "", fmt.Errorf("사업을 찾을 수 없습니다")
	}
	return org, nil
}

func (r *WBRepo) AssertCustomersActive(ids []string) error {
	uniq, err := uniqueCustomerIDs(ids, true)
	if err != nil {
		return err
	}
	// 95-258: 수천 곳도 건별 조회 없이 500개씩 묶어 확인한다(같은 규칙: 활성 + 고객 유형).
	for start := 0; start < len(uniq); start += 500 {
		end := start + 500
		if end > len(uniq) {
			end = len(uniq)
		}
		part := uniq[start:end]
		args := make([]any, len(part))
		for i, id := range part {
			args[i] = id
		}
		var n int
		if err := r.db.QueryRow(`SELECT COUNT(*) FROM customers WHERE is_active=1
			AND COALESCE(NULLIF(TRIM(party_kind),''),'customer')='customer' AND customer_id IN (`+lookupPlaceholders(len(part))+`)`, args...).Scan(&n); err != nil {
			return err
		}
		if n != len(part) {
			return fmt.Errorf("고객을 찾을 수 없습니다")
		}
	}
	return nil
}

// SearchWorkTaskCustomers Lookup 어댑터. 사업 소속 여부는 project_sites 만 본다.
func (r *WBRepo) SearchWorkTaskCustomers(q, projectID string, selected []string, limit int) ([]WorkTaskSite, error) {
	q = strings.TrimSpace(q)
	projectID = strings.TrimSpace(projectID)
	if limit <= 0 || limit > 20 {
		limit = 20
	}
	sel, _ := uniqueCustomerIDs(selected, false)
	if len(sel) == 0 && projectID != "" {
		return r.SearchProjectSitePool(projectID, q, 100)
	}
	if len(sel) == 0 && utf8.RuneCountInString(q) < 2 {
		return nil, nil
	}
	lq := CustomerQuery{Scope: ScopeSite, Limit: limit}
	if len(sel) > 0 {
		lq.IncludeIDs = sel
		lq.Q = ""
		lq.Limit = len(sel)
	} else {
		lq.Q = q
	}
	opts, _, err := NewCustomerRepo(r.db).Lookup(lq)
	if err != nil {
		return nil, err
	}
	if len(sel) > 0 {
		want := map[string]bool{}
		for _, id := range sel {
			want[id] = true
		}
		var keep []CustomerOption
		for _, o := range opts {
			if want[o.ID] {
				keep = append(keep, o)
			}
		}
		opts = keep
	}
	onProj := map[string]bool{}
	if projectID != "" && len(opts) > 0 {
		ids := make([]string, 0, len(opts))
		for _, o := range opts {
			ids = append(ids, o.ID)
		}
		ph := lookupPlaceholders(len(ids))
		args := []any{projectID}
		for _, id := range ids {
			args = append(args, id)
		}
		rows, err := r.db.Query(`SELECT customer_id FROM project_sites
			WHERE project_id=? AND is_active=1 AND status != 'excluded' AND customer_id IN (`+ph+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			onProj[id] = true
		}
		rows.Close()
	}
	var out []WorkTaskSite
	for _, o := range opts {
		it := WorkTaskSite{
			SiteID: o.ID, CustomerID: o.ID, SiteName: o.Name,
			ParentName: o.ParentName, Region: o.Region, OnProject: onProj[o.ID],
		}
		out = append(out, it)
	}
	return out, nil
}

type SiteWorkItem struct {
	SiteID       string
	TaskID       string
	Title        string
	WorkSubtype  string
	Status       string
	WorkDate     string
	CompleteDate string
	CompleteNote string
}

func (it SiteWorkItem) Line() string {
	var parts []string
	if lab := model.WorkSubtypeLabel(it.WorkSubtype); lab != "" {
		parts = append(parts, lab)
	}
	if strings.TrimSpace(it.Title) != "" {
		parts = append(parts, strings.TrimSpace(it.Title))
	}
	if it.Status == model.WBTaskComplete {
		parts = append(parts, "완료")
	}
	return strings.Join(parts, " · ")
}

func (r *WBRepo) ListSiteWorksByProject(projectID string) (map[string][]SiteWorkItem, error) {
	projectID = strings.TrimSpace(projectID)
	out := map[string][]SiteWorkItem{}
	if projectID == "" {
		return out, nil
	}
	rows, err := r.db.Query(`
		SELECT s.id, t.task_id, t.title, COALESCE(t.work_subtype,''), COALESCE(t.status,''),
		       COALESCE(t.work_date,''), COALESCE(t.complete_date,''), COALESCE(t.complete_note,'')
		FROM work_task_sites w
		JOIN work_tasks t ON t.task_id=w.task_id
		JOIN project_sites s ON s.project_id=? AND s.is_active=1
		  AND (
		    (TRIM(COALESCE(w.project_site_id,'')) != '' AND s.id=w.project_site_id)
		    OR (TRIM(COALESCE(w.project_site_id,'')) = '' AND s.customer_id=w.customer_id)
		  )
		WHERE t.work_type=? AND t.project_id=?
		ORDER BY s.id,
		         COALESCE(NULLIF(t.complete_date,''), NULLIF(t.work_date,''), t.updated_at) DESC`,
		projectID, model.WBWorkProjectWork, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var it SiteWorkItem
		if err := rows.Scan(&it.SiteID, &it.TaskID, &it.Title, &it.WorkSubtype, &it.Status,
			&it.WorkDate, &it.CompleteDate, &it.CompleteNote); err != nil {
			return nil, err
		}
		out[it.SiteID] = append(out[it.SiteID], it)
	}
	return out, rows.Err()
}

func (r *WBRepo) SyncSitesOnProjectWorkComplete(t *model.WorkTask, userID string) error {
	if t == nil || t.WorkType != model.WBWorkProjectWork || t.Status != model.WBTaskComplete {
		return nil
	}
	if strings.TrimSpace(t.ProjectID) == "" {
		return nil
	}
	sites, err := r.ListTaskSites(t.TaskID)
	if err != nil {
		return err
	}
	pe := NewProjectEquipRepo(r.db)
	var ids []string
	for _, s := range sites {
		psid := strings.TrimSpace(s.ProjectSiteID)
		if psid == "" {
			continue
		}
		cur, err := pe.GetSite(psid)
		if err != nil || cur == nil {
			continue
		}
		if !model.SiteAcceptsWorkCompleteStatus(cur.Status) {
			continue
		}
		ids = append(ids, psid)
	}
	if len(ids) == 0 {
		return nil
	}
	eventDate := strings.TrimSpace(t.CompleteDate)
	if eventDate == "" {
		eventDate = strings.TrimSpace(t.WorkDate)
	}
	note := "일일업무 완료"
	if lab := model.WorkSubtypeLabel(t.WorkSubtype); lab != "" {
		note += " · " + lab
	}
	if strings.TrimSpace(t.Title) != "" {
		note += " · " + strings.TrimSpace(t.Title)
	}
	if strings.TrimSpace(t.CompleteNote) != "" {
		note += " · " + strings.TrimSpace(t.CompleteNote)
	}
	return pe.applyBulkSiteStatus(t.ProjectID, userID, model.WorkCompleteSiteStatus(), eventDate, note, "ui", ids)
}

// ListWorkPickProjects 작업 폼 사업 후보. 95-87: 주관 또는 유관 부서만. OrgAll 은 전체.
func (r *WBRepo) ListWorkPickProjects(orgID string) ([]model.WorkProject, error) {
	q := `
		SELECT p.project_id, p.name, COALESCE(p.project_kind,''), COALESCE(p.status,'active'), COALESCE(p.org_id,'')
		FROM work_projects p
		WHERE COALESCE(p.status,'') NOT IN ('archived','complete','cancelled')`
	var args []interface{}
	orgID = strings.TrimSpace(orgID)
	if orgID != "" && orgID != OrgAll {
		q += ` AND (TRIM(COALESCE(p.org_id,''))=? OR EXISTS (
			SELECT 1 FROM work_project_orgs r WHERE r.project_id=p.project_id AND r.org_id=?))`
		args = append(args, orgID, orgID)
	} else if orgID == "" {
		q += ` AND 1=0`
	}
	q += ` ORDER BY CASE COALESCE(p.project_kind,'')
			WHEN 'build' THEN 0 WHEN 'construction' THEN 1 ELSE 2 END, p.name`
	rows, err := r.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.WorkProject
	for rows.Next() {
		var p model.WorkProject
		if err := rows.Scan(&p.ProjectID, &p.Name, &p.ProjectKind, &p.Status, &p.OrgID); err != nil {
			return nil, err
		}
		p.Related = orgID != "" && orgID != OrgAll && strings.TrimSpace(p.OrgID) != orgID
		out = append(out, p)
	}
	return out, rows.Err()
}
