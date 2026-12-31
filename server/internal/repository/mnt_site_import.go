package repository

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"customer-support/internal/model"
)

// 95-294: 사업별 점검 사이트 등록. 가져오기·엑셀·직접 추가가 모두 ApplySiteImport 하나를 쓴다.

// SiteImportNewProject 적용할 때 만드는 대상 사업. TemplateID 의 발주처·계약 구분을 이어받는다.
type SiteImportNewProject struct {
	Name       string
	TemplateID string
}

// SiteImportContract 사이트 계약 정보.
type SiteImportContract struct {
	ContractNo, StartDate, EndDate string
	Amount                         int64
	VatIncluded                    bool
	ContactName, ContactPhone      string
	Note                           string
}

// Empty 입력한 값이 없는지.
func (c SiteImportContract) Empty() bool { return c == SiteImportContract{} }

// SiteImportNewCustomer 새로 만드는 고객.
type SiteImportNewCustomer struct {
	Name, Sido, Sigungu, OrgCode, Address, Phone string
}

// SiteImportRow 등록할 사이트 한 줄.
type SiteImportRow struct {
	DestProject    string // 사업 ID 또는 SiteImportPlan.NewProjects 의 키
	CustomerID     string
	NewCustomer    *SiteImportNewCustomer
	Products       []string
	Cycle          string
	OverwriteCycle bool
	ContactNote    string
	DefaultUserID  string
	Contract       SiteImportContract
	Label          string // 건너뜀 안내용
}

type SiteImportPlan struct {
	OrgID, Source, FileName, Actor string
	Year                           int
	NewProjects                    map[string]SiteImportNewProject
	Rows                           []SiteImportRow
}

type SiteImportSkip struct {
	Label  string `json:"label"`
	Reason string `json:"reason"`
}

type SiteImportResult struct {
	Added    int // 새 점검대상이 생긴 사이트 수
	Skipped  []SiteImportSkip
	Projects []string // 새로 만든 사업 ID
}

var mntImportCycles = map[string]bool{"monthly": true, "odd_bimonthly": true, "even_bimonthly": true, "quarterly": true, "semi": true, "yearly": true}

// ApplySiteImport 한 트랜잭션. 하나라도 실패하면 아무것도 남기지 않는다. 다시 실행해도 중복이 생기지 않는다.
func (r *MaintenanceRepo) ApplySiteImport(plan SiteImportPlan) (SiteImportResult, error) {
	var res SiteImportResult
	orgID, err := RequireInsertOrg(plan.OrgID)
	if err != nil {
		return res, err
	}
	if len(plan.Rows) == 0 {
		return res, fmt.Errorf("가져올 사이트를 선택하세요")
	}
	now := r.nowTime().Format("2006-01-02 15:04:05")
	chk := NewAssigneeOrgChecker(r.db) // 트랜잭션 전에 읽는다
	for _, row := range plan.Rows {
		if row.DefaultUserID != "" && !chk.Belongs(orgID, row.DefaultUserID) {
			return res, fmt.Errorf("%s: 다른 조직의 담당자입니다", row.Label)
		}
	}
	tx, err := r.db.Begin()
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback() }()

	projects := map[string]string{}
	batches := map[string]string{}
	added := map[string]int{}
	skipped := map[string][]SiteImportSkip{}
	for _, row := range plan.Rows {
		pid, err := r.importDestProject(tx, plan, orgID, row.DestProject, projects, &res, now)
		if err != nil {
			return res, err
		}
		if _, ok := batches[pid]; !ok {
			batches[pid] = randomID("mib_")
		}
		skip := func(reason string) {
			s := SiteImportSkip{Label: row.Label, Reason: reason}
			res.Skipped = append(res.Skipped, s)
			skipped[pid] = append(skipped[pid], s)
		}
		if row.Cycle != "" && !mntImportCycles[row.Cycle] {
			return res, fmt.Errorf("%s: 점검주기를 확인하세요", row.Label)
		}
		if c := row.Contract; c.StartDate != "" && c.EndDate != "" && c.EndDate < c.StartDate {
			return res, fmt.Errorf("%s: 계약종료일이 시작일보다 빠릅니다", row.Label)
		}
		cid := strings.TrimSpace(row.CustomerID)
		if cid == "" {
			if row.NewCustomer == nil || strings.TrimSpace(row.NewCustomer.Name) == "" {
				skip("고객이 정해지지 않았습니다")
				continue
			}
			cid, err = importCustomer(tx, orgID, *row.NewCustomer, plan.Actor, now)
			if err != nil {
				return res, fmt.Errorf("%s: %w", row.Label, err)
			}
		}
		var name, custOrg, sido, sigungu, address string
		if err := tx.QueryRow(`SELECT COALESCE(org_name,''), COALESCE(org_id,''), COALESCE(addr_sido,''), COALESCE(addr_sigungu,''), COALESCE(address,'')
			FROM customers WHERE customer_id=?`, cid).Scan(&name, &custOrg, &sido, &sigungu, &address); err != nil {
			return res, fmt.Errorf("%s: 고객을 찾을 수 없습니다", row.Label)
		}
		if custOrg != "" && custOrg != orgID {
			return res, fmt.Errorf("%s: 다른 조직의 고객입니다", row.Label)
		}

		// 점검 설정은 고객당 1행(연도 무관). 없으면 만들고, 주기는 고른 경우에만 덮어쓴다.
		var cfgOrg, region, cycle string
		err = tx.QueryRow(`SELECT COALESCE(org_id,''), COALESCE(region,''), COALESCE(inspection_cycle,'monthly')
			FROM maintenance_site_config WHERE customer_id=?`, cid).Scan(&cfgOrg, &region, &cycle)
		switch {
		case err == sql.ErrNoRows:
			region = strings.TrimSpace(sigungu)
			if region == "" {
				region = model.ShortRegionName(sido)
			}
			klas, rfid := 0, 0
			for _, p := range row.Products {
				switch model.VisitProductSlotKey(p) {
				case "klas":
					klas = 1
				case "rfid":
					rfid = 1
				}
			}
			if _, err := tx.Exec(`INSERT INTO maintenance_site_config
				(customer_id, short_name, region, has_klas, has_rfid, inspection_cycle, entry_category, org_id, is_test)
				VALUES (?,?,?,?,?,?, 'normal', ?, ?)`, cid, name, region, klas, rfid, firstNonBlank(row.Cycle, "monthly"), orgID, stampIsTest()); err != nil {
				return res, err
			}
		case err != nil:
			return res, err
		default:
			if cfgOrg != "" && cfgOrg != orgID {
				return res, fmt.Errorf("%s: 다른 조직의 점검 사이트입니다", row.Label)
			}
			if row.OverwriteCycle && row.Cycle != "" && row.Cycle != cycle {
				if _, err := tx.Exec(`UPDATE maintenance_site_config SET inspection_cycle=?, updated_at=CURRENT_TIMESTAMP WHERE customer_id=?`, row.Cycle, cid); err != nil {
					return res, err
				}
			}
		}
		if row.DefaultUserID != "" {
			var n int
			_ = tx.QueryRow(`SELECT COUNT(*) FROM maintenance_site_assignees WHERE customer_id=?`, cid).Scan(&n)
			if n == 0 {
				if _, err := tx.Exec(`INSERT INTO maintenance_site_assignees(customer_id, user_id, role, sort_order) VALUES (?,?,?,0)`,
					cid, row.DefaultUserID, model.WBMemberOwner); err != nil {
					return res, err
				}
			}
		}

		var siteID, status string
		var active int
		err = tx.QueryRow(`SELECT id, status, is_active FROM project_sites WHERE project_id=? AND customer_id=?`, pid, cid).Scan(&siteID, &status, &active)
		if err == sql.ErrNoRows {
			siteName := name
			var n int
			_ = tx.QueryRow(`SELECT COUNT(*) FROM project_sites WHERE project_id=? AND site_name=?`, pid, siteName).Scan(&n)
			if n > 0 {
				siteName = name + " (" + cid + ")"
			}
			siteID = randomID("ps_")
			if _, err := tx.Exec(`INSERT INTO project_sites(id, project_id, customer_id, site_name, region, address, contact_note, org_id)
				VALUES (?,?,?,?,?,?,?,?)`, siteID, pid, cid, siteName, region, address, row.ContactNote, orgID); err != nil {
				return res, fmt.Errorf("%s: %w", row.Label, err)
			}
		} else if err != nil {
			return res, err
		} else if active == 0 || status == "excluded" {
			if _, err := tx.Exec(`UPDATE project_sites SET is_active=1, status='planned', excluded_reason='' WHERE id=?`, siteID); err != nil {
				return res, err
			}
		}

		products := row.Products
		if len(products) == 0 {
			products = []string{""}
		}
		fresh := false
		for _, p := range products {
			out, err := tx.Exec(`INSERT INTO project_site_mnt_items(id, project_site_id, product_type, source, batch_id, created_at, created_by)
				VALUES (?,?,?,?,?,?,?)
				ON CONFLICT(project_site_id, product_type) DO UPDATE SET is_active=1, batch_id=excluded.batch_id WHERE is_active=0`,
				randomID("psi_"), siteID, strings.TrimSpace(p), plan.Source, batches[pid], now, plan.Actor)
			if err != nil {
				return res, err
			}
			if n, _ := out.RowsAffected(); n > 0 {
				fresh = true
			}
		}
		if !row.Contract.Empty() {
			if err := upsertContractTx(tx, siteID, orgID, row.Contract, plan.Actor, now); err != nil {
				return res, err
			}
		}
		if !fresh {
			skip("이미 등록돼 있습니다")
			continue
		}
		added[pid]++
		res.Added++
	}
	for pid, id := range batches {
		if added[pid] == 0 {
			continue
		}
		js, _ := json.Marshal(skipped[pid])
		if _, err := tx.Exec(`INSERT INTO mnt_import_batches(id, org_id, dest_project_id, source, file_name, added, skipped_json, by_user, at)
			VALUES (?,?,?,?,?,?,?,?,?)`, id, orgID, pid, plan.Source, plan.FileName, added[pid], string(js), plan.Actor, now); err != nil {
			return res, err
		}
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	for _, pid := range res.Projects {
		logCreate(r.db, "work_projects", "project_id", pid, workProjectName(r.db, pid))
	}
	mntItemSnapshots.Delete(r.db)
	r.invalidateOpenUnassignedSlotsCache()
	return res, nil
}

func firstNonBlank(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func (r *MaintenanceRepo) importDestProject(tx *sql.Tx, plan SiteImportPlan, orgID, key string, done map[string]string, res *SiteImportResult, now string) (string, error) {
	key = strings.TrimSpace(key)
	if id, ok := done[key]; ok {
		return id, nil
	}
	spec, isNew := plan.NewProjects[key]
	if !isNew {
		var org string
		var year int
		if err := tx.QueryRow(`SELECT COALESCE(org_id,''), COALESCE(plan_year,0) FROM work_projects WHERE project_id=?`, key).Scan(&org, &year); err != nil {
			return "", fmt.Errorf("대상 사업을 선택하세요")
		}
		if org != orgID {
			return "", fmt.Errorf("다른 조직의 사업입니다")
		}
		if year != plan.Year {
			return "", fmt.Errorf("대상 사업은 %d년 사업이어야 합니다", plan.Year)
		}
		done[key] = key
		return key, nil
	}
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		return "", fmt.Errorf("새 사업 이름을 입력하세요")
	}
	var exist string
	own, ownArgs := mustOrgSQL("", orgID)
	if err := tx.QueryRow(`SELECT project_id FROM work_projects WHERE plan_year=? AND name=? AND status!='archived'`+own,
		append([]interface{}{plan.Year, name}, ownArgs...)...).Scan(&exist); err == nil {
		done[key] = exist // 같은 이름이 있으면 다시 만들지 않는다
		return exist, nil
	}
	n, err := nextSeqTx(tx, "work_project")
	if err != nil {
		return "", err
	}
	id := fmt.Sprintf("WP-%03d", n)
	if _, err := tx.Exec(`INSERT INTO work_projects (project_id, name, plan_year, start_date, end_date, status, color, org_id, is_test)
		VALUES (?,?,?,?,?, 'active', '#3B82F6', ?, ?)`, id, name, plan.Year,
		fmt.Sprintf("%d-01-01", plan.Year), fmt.Sprintf("%d-12-31", plan.Year), orgID, stampIsTest()); err != nil {
		return "", err
	}
	if spec.TemplateID != "" {
		var tplOrg string
		if err := tx.QueryRow(`SELECT COALESCE(org_id,'') FROM work_projects WHERE project_id=?`, spec.TemplateID).Scan(&tplOrg); err != nil && err != sql.ErrNoRows {
			return "", err
		}
		if tplOrg == orgID { // 발주처·계약 구분은 우리 조직의 원본에서만 이어받는다
			if _, err := tx.Exec(`UPDATE work_projects SET
				(ordering_party, ordering_party_id, customer_id, contract_type, billing_type, color) =
				(SELECT ordering_party, ordering_party_id, customer_id, contract_type, billing_type, color FROM work_projects WHERE project_id=?)
				WHERE project_id=?`, spec.TemplateID, id); err != nil {
				return "", err
			}
		}
	}
	done[key] = id
	res.Projects = append(res.Projects, id)
	return id, nil
}

func importCustomer(tx *sql.Tx, orgID string, c SiteImportNewCustomer, actor, now string) (string, error) {
	name := strings.TrimSpace(c.Name)
	var id string
	own, ownArgs := mustOrgSQL("", orgID)
	err := tx.QueryRow(`SELECT customer_id FROM customers WHERE org_name=? AND is_active=1 AND COALESCE(addr_sido,'')=?`+own,
		append([]interface{}{name, c.Sido}, ownArgs...)...).Scan(&id)
	if err == nil {
		return id, nil // 다시 실행해도 같은 고객
	}
	if err != sql.ErrNoRows {
		return "", err
	}
	id, err = nextCustomerIDTx(tx, c.Phone)
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(`INSERT INTO customers (customer_id, org_name, official_name, main_phone, addr_sido, addr_sigungu, address, org_code,
		is_active, party_kind, org_id, needs_review, review_reason, created_by_name, created_at, updated_at, is_test)
		VALUES (?,?,?,?,?,?,?,?,1,'customer',?,1,?,?,?,?,?)`,
		id, name, name, c.Phone, c.Sido, c.Sigungu, c.Address, c.OrgCode, orgID, "정기점검 사이트 등록으로 만든 고객", actor, now, now, stampIsTest())
	if err != nil {
		return "", err
	}
	return id, nil
}

// MatchImportSites 이름이 같은 우리 조직의 고객.
func (r *MaintenanceRepo) MatchImportSites(orgID string, names []string) (map[string][]CustomerOption, error) {
	idx, err := NewCustomerRepo(r.db).LoadImportSiteIndex()
	if err != nil {
		return nil, err
	}
	out := map[string][]CustomerOption{}
	for _, name := range names {
		for _, m := range idx.matches(name) {
			var org, sido, sigungu string
			if r.db.QueryRow(`SELECT COALESCE(org_id,''), COALESCE(addr_sido,''), COALESCE(addr_sigungu,'') FROM customers WHERE customer_id=?`,
				m.ID).Scan(&org, &sido, &sigungu) != nil || (org != "" && org != orgID) {
				continue
			}
			out[name] = append(out[name], CustomerOption{ID: m.ID, Name: m.Name, Region: strings.TrimSpace(sido + " " + sigungu)})
		}
	}
	return out, nil
}

// YearProject 그 해 조직 사업(가져오기 1단계·대상 선택).
type YearProject struct {
	ID, Name string
	Sites    int
}

func (r *MaintenanceRepo) ProjectsOfYear(orgID string, year int) []YearProject {
	own, ownArgs := mustOrgSQL("w", orgID)
	rows, err := r.db.Query(`SELECT w.project_id, w.name,
		(SELECT COUNT(*) FROM project_sites s WHERE s.project_id=w.project_id AND s.is_active=1 AND s.status!='excluded' AND COALESCE(s.customer_id,'')!='')
		FROM work_projects w WHERE w.plan_year=? AND w.status!='archived'`+own+` ORDER BY w.name, w.project_id`, append([]interface{}{year}, ownArgs...)...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []YearProject
	for rows.Next() {
		var p YearProject
		if rows.Scan(&p.ID, &p.Name, &p.Sites) == nil {
			out = append(out, p)
		}
	}
	return out
}

// CustomerBrief 후보 표시용.
type CustomerBrief struct {
	Name, Region string
	Active       bool
}

func (r *MaintenanceRepo) CustomerBriefs(orgID string) map[string]CustomerBrief {
	out := map[string]CustomerBrief{}
	rows, err := r.db.Query(`SELECT customer_id, COALESCE(org_name,''), COALESCE(NULLIF(addr_sigungu,''), addr_sido, ''), COALESCE(is_active,1)
		FROM customers WHERE COALESCE(org_id,'') IN ('', ?)`, orgID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var b CustomerBrief
		var active int
		if rows.Scan(&id, &b.Name, &b.Region, &active) == nil {
			b.Active = active == 1
			out[id] = b
		}
	}
	return out
}

// ActiveProjectSites 고객 → project_sites id.
func (r *MaintenanceRepo) ActiveProjectSites(orgID, projectID string) map[string]string {
	out := map[string]string{}
	own, ownArgs := mustOrgSQL("", orgID)
	rows, err := r.db.Query(`SELECT customer_id, id FROM project_sites
		WHERE project_id=? AND is_active=1 AND status!='excluded' AND COALESCE(customer_id,'')!=''`+own, append([]interface{}{projectID}, ownArgs...)...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c, id string
		if rows.Scan(&c, &id) == nil {
			out[c] = id
		}
	}
	return out
}

// RegisteredProducts 대상 사업에 이미 등록한 고객별 점검대상.
func (r *MaintenanceRepo) RegisteredProducts(projectID string) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	rows, err := r.db.Query(`SELECT ps.customer_id, i.product_type FROM project_site_mnt_items i
		JOIN project_sites ps ON ps.id=i.project_site_id
		WHERE ps.project_id=? AND i.is_active=1 AND ps.is_active=1 AND ps.status!='excluded'`, projectID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c, p string
		if rows.Scan(&c, &p) == nil {
			if out[c] == nil {
				out[c] = map[string]bool{}
			}
			out[c][p] = true
		}
	}
	return out
}
