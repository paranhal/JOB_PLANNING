package repository

import (
	"database/sql"
	"fmt"
	"strings"

	"customer-support/internal/model"
)

// 95-294: 사업 사이트의 계약 정보(연도별 여러 건).

type SiteContract struct {
	ID, ProjectSiteID string
	SiteImportContract
}

type ContractSite struct {
	ID, ProjectID, ProjectName, SiteName, OrgID string
}

func (r *MaintenanceRepo) ContractSite(siteID string) (*ContractSite, error) {
	var s ContractSite
	err := r.db.QueryRow(`SELECT ps.id, ps.project_id, COALESCE(w.name,''), ps.site_name, ps.org_id
		FROM project_sites ps LEFT JOIN work_projects w ON w.project_id=ps.project_id WHERE ps.id=?`, strings.TrimSpace(siteID)).
		Scan(&s.ID, &s.ProjectID, &s.ProjectName, &s.SiteName, &s.OrgID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *MaintenanceRepo) ListSiteContracts(siteID string) ([]SiteContract, error) {
	rows, err := r.db.Query(`SELECT id, project_site_id, contract_no, start_date, end_date, amount, vat_included, contact_name, contact_phone, note
		FROM project_site_contracts WHERE project_site_id=? ORDER BY start_date DESC, created_at DESC`, siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SiteContract
	for rows.Next() {
		var c SiteContract
		var vat int
		if err := rows.Scan(&c.ID, &c.ProjectSiteID, &c.ContractNo, &c.StartDate, &c.EndDate, &c.Amount, &vat, &c.ContactName, &c.ContactPhone, &c.Note); err != nil {
			return nil, err
		}
		c.VatIncluded = vat == 1
		out = append(out, c)
	}
	return out, rows.Err()
}

func checkContract(c *SiteImportContract) error {
	for _, d := range []*string{&c.StartDate, &c.EndDate} {
		if strings.TrimSpace(*d) == "" {
			*d = ""
			continue
		}
		v, err := model.ParseAppDate(*d)
		if err != nil {
			return fmt.Errorf("계약 날짜를 확인하세요")
		}
		*d = v
	}
	if c.StartDate != "" && c.EndDate != "" && c.EndDate < c.StartDate {
		return fmt.Errorf("계약종료일이 시작일보다 빠릅니다")
	}
	if c.Amount < 0 {
		return fmt.Errorf("계약금액을 확인하세요")
	}
	return nil
}

// SaveSiteContract id 가 비면 추가, 있으면 그 사이트의 계약만 수정한다.
func (r *MaintenanceRepo) SaveSiteContract(orgID, siteID, id string, c SiteImportContract, actor string) error {
	site, err := r.ContractSite(siteID)
	if err != nil {
		return err
	}
	if site == nil || site.OrgID != orgID {
		return fmt.Errorf("사이트를 찾을 수 없습니다")
	}
	if err := checkContract(&c); err != nil {
		return err
	}
	if c.Empty() {
		return fmt.Errorf("계약 내용을 입력하세요")
	}
	now := r.nowTime().Format("2006-01-02 15:04:05")
	if id == "" {
		_, err = r.db.Exec(`INSERT INTO project_site_contracts(id, project_site_id, contract_no, start_date, end_date, amount, vat_included,
			contact_name, contact_phone, note, org_id, created_at, created_by, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			randomID("psc_"), siteID, c.ContractNo, c.StartDate, c.EndDate, c.Amount, boolToInt(c.VatIncluded), c.ContactName, c.ContactPhone, c.Note, orgID, now, actor, now)
		return err
	}
	res, err := r.db.Exec(`UPDATE project_site_contracts SET contract_no=?, start_date=?, end_date=?, amount=?, vat_included=?, contact_name=?,
		contact_phone=?, note=?, updated_at=? WHERE id=? AND project_site_id=?`,
		c.ContractNo, c.StartDate, c.EndDate, c.Amount, boolToInt(c.VatIncluded), c.ContactName, c.ContactPhone, c.Note, now, id, siteID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("계약을 찾을 수 없습니다")
	}
	return nil
}

// upsertContractTx 가져오기·엑셀: 같은 계약번호·시작일이면 고치고 아니면 추가한다.
func upsertContractTx(tx *sql.Tx, siteID, orgID string, c SiteImportContract, actor, now string) error {
	var id string
	err := tx.QueryRow(`SELECT id FROM project_site_contracts WHERE project_site_id=? AND contract_no=? AND start_date=?`, siteID, c.ContractNo, c.StartDate).Scan(&id)
	if err == nil {
		_, err = tx.Exec(`UPDATE project_site_contracts SET end_date=?, amount=?, vat_included=?, contact_name=?, contact_phone=?, note=?, updated_at=? WHERE id=?`,
			c.EndDate, c.Amount, boolToInt(c.VatIncluded), c.ContactName, c.ContactPhone, c.Note, now, id)
		return err
	}
	if err != sql.ErrNoRows {
		return err
	}
	_, err = tx.Exec(`INSERT INTO project_site_contracts(id, project_site_id, contract_no, start_date, end_date, amount, vat_included,
		contact_name, contact_phone, note, org_id, created_at, created_by, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		randomID("psc_"), siteID, c.ContractNo, c.StartDate, c.EndDate, c.Amount, boolToInt(c.VatIncluded), c.ContactName, c.ContactPhone, c.Note, orgID, now, actor, now)
	return err
}

// ContractSiteRow 사업별 사이트와 계약 건수.
type ContractSiteRow struct {
	ID, SiteName, OrgID, LastEnd string
	Count                        int
}

func (r *MaintenanceRepo) ContractSitesOfProject(projectID string) ([]ContractSiteRow, error) {
	rows, err := r.db.Query(`SELECT ps.id, ps.site_name, ps.org_id, COUNT(c.id), COALESCE(MAX(c.end_date),'')
		FROM project_sites ps LEFT JOIN project_site_contracts c ON c.project_site_id=ps.id
		WHERE ps.project_id=? AND ps.is_active=1 AND ps.status!='excluded'
		GROUP BY ps.id, ps.site_name, ps.org_id ORDER BY ps.site_name`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ContractSiteRow
	for rows.Next() {
		var s ContractSiteRow
		if err := rows.Scan(&s.ID, &s.SiteName, &s.OrgID, &s.Count, &s.LastEnd); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
