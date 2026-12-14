package repository

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"customer-support/internal/model"
)

type SalesRepo struct {
	db       *sql.DB
	codeRepo *CodeRepo
}

func NewSalesRepo(db *sql.DB) *SalesRepo {
	return &SalesRepo{db: db, codeRepo: NewCodeRepo(db)}
}

func (r *SalesRepo) Stages() ([]model.SalesStageDef, error) {
	return r.StagesFor(model.SalesDealBuild)
}

func (r *SalesRepo) StagesFor(dealType string) ([]model.SalesStageDef, error) {
	_ = dealType
	stageCodes, err := r.codeRepo.ActiveByGroup(model.SalesCodeGroupStage4)
	if err != nil {
		return model.LoadSalesStages(nil, nil), err
	}
	probCodes, err := r.codeRepo.ActiveByGroup(model.SalesCodeGroupStage4Prob)
	if err != nil {
		return model.LoadSalesStages(stageCodes, nil), err
	}
	return model.LoadSalesStages(stageCodes, probCodes), nil
}

func (r *SalesRepo) allStageDefs() []model.SalesStageDef {
	cur, _ := r.StagesFor("")
	old, _ := r.codeRepo.ListByGroup(model.SalesCodeGroupStage)
	supply, _ := r.codeRepo.ListByGroup(model.SalesCodeGroupSupplyStage)
	return append(append(cur, model.LoadSalesStages(old, nil)...), model.LoadSalesSupplyStages(supply)...)
}

const salesSelect = `
	SELECT s.sales_id, s.name, COALESCE(s.is_tentative_name,0), COALESCE(s.tentative_name,''), COALESCE(s.stage,'lead'),
		COALESCE(s.probability,0), s.probability_override,
		COALESCE(s.customer_id,''), COALESCE(s.prospect_name,''), COALESCE(s.prospect_region,''),
		COALESCE(s.customer_confirmed,0),
		COALESCE(s.expected_ym,''), COALESCE(s.expected_precision,'month'), COALESCE(s.expected_ym_confirmed,0),
		COALESCE(s.expected_amount,0), COALESCE(s.expected_amount_confirmed,0),
		COALESCE(s.sales_owner,''), COALESCE(s.sales_owner_id,''),
		COALESCE(s.competitor,''), COALESCE(s.lead_source,''), COALESCE(s.lost_reason,''),
		COALESCE(s.status,'active'), COALESCE(s.notes,''),
		COALESCE(s.legacy_stage,''), COALESCE(s.won_at,''), COALESCE(s.contracted_at,''),
		COALESCE(s.deal_type,'build'), COALESCE(s.po_no,''), COALESCE(s.delivered_at,''),
		COALESCE(s.sales_no,''), COALESCE(s.bid_status,''), COALESCE(s.close_reason,''),
		COALESCE(s.rfp_received_at,''), s.win_prob, s.probability_final,
		COALESCE(s.awarded_amount,0), COALESCE(s.contract_amount,0),
		COALESCE(s.contract_target,''), COALESCE(s.procurement_route,''), COALESCE(s.contract_method,''),
		COALESCE(s.bid_eval_method,''), COALESCE(s.mall_contract_type,''),
		COALESCE(s.drop_reason_code,''), COALESCE(s.drop_reason,''), COALESCE(s.dropped_at,''),
		COALESCE(s.dropped_by,''), COALESCE(s.dropped_from_stage,''), COALESCE(s.prev_sales_id,''),
		COALESCE(s.biz_type,''), COALESCE(s.budget_year,0), COALESCE(s.budget_status,''),
		COALESCE(s.dormant_until,''), COALESCE(s.dormant_reason,''), COALESCE(s.dormant_at,''), COALESCE(s.dormant_by,''),
		COALESCE(s.bid_ym,''), COALESCE(s.revenue_ym,''), COALESCE(s.revenue_from,''), COALESCE(s.revenue_to,''),
		COALESCE(s.billing_cycle,''), COALESCE(s.amount_vat_included,0),
		COALESCE(s.created_at,''), COALESCE(s.updated_at,''),
		COALESCE(s.created_by_user_id,''), COALESCE(s.created_by_name,''),
		COALESCE(cu.org_name,''),
		COALESCE(s.org_id,''),
		COALESCE(NULLIF(TRIM(og.short_name),''), NULLIF(TRIM(og.org_name),''), ''),
		COALESCE(s.created_via,'')
	FROM sales_projects s
	LEFT JOIN customers cu ON cu.customer_id = s.customer_id
	LEFT JOIN orgs og ON og.org_id = s.org_id`

func (r *SalesRepo) List(search, status, stage string) ([]model.SalesProject, error) {
	return r.ListFilter(SalesListFilter{Search: search, Status: status, Stage: stage, DealType: model.SalesDealAll, OrgID: OrgAll})
}

type SalesListFilter struct {
	Search           string
	Status           string
	Stage            string
	Owner            string
	Period           string
	Customer         string
	AmountConfirmed  string
	IncludeClosed    bool
	IncludeDormant   bool
	CloseReason      string
	ContractTarget   string
	ProcurementRoute string
	ContractMethod   string
	BidEvalMethod    string
	MallContractType string
	DealType         string
	BizType          string
	BudgetYear       int
	BudgetStatus     string
	ExpectedFrom     string
	ExpectedTo       string
	GroupID          string
	OrgID            string
	PersonName       string
	PersonUserID     string
	OwnerUserID      string // MyScope 전용. Owner(이름 필터)와 혼동 금지.
	MyScope          bool
	MissingNeeded    bool
}

func appendSalesOrgOrOwner(q string, args []interface{}, alias, orgID, ownerUserID string, myScope bool) (string, []interface{}) {
	orgID = strings.TrimSpace(orgID)
	uid := strings.TrimSpace(ownerUserID)
	a := strings.TrimSpace(alias)
	if a == "" {
		a = "s"
	}
	col := a + ".org_id"
	own := a + ".sales_owner_id"
	ownerSQL := fmt.Sprintf(`(%s=? OR EXISTS (SELECT 1 FROM sales_project_owners _so WHERE _so.sales_id=%s.sales_id AND _so.user_id=?))`, own, a)
	if myScope {
		switch {
		case uid != "" && orgID != "" && orgID != OrgAll:
			q += fmt.Sprintf(` AND (%s=? OR %s)`, col, ownerSQL)
			return q, append(args, orgID, uid, uid)
		case uid != "":
			q += ` AND ` + ownerSQL
			return q, append(args, uid, uid)
		case orgID != "" && orgID != OrgAll:
			return appendOrg(q, args, a, orgID)
		default:
			return q + ` AND 1=0`, args
		}
	}
	if orgID == "" {
		return q + ` AND 1=0`, args
	}
	return appendOrg(q, args, a, orgID)
}

func (r *SalesRepo) ListFilter(f SalesListFilter) ([]model.SalesProject, error) {
	q := salesSelect + ` WHERE 1=1`
	var args []interface{}
	if f.MyScope {
		q, args = appendSalesOrgOrOwner(q, args, "s", f.OrgID, f.OwnerUserID, true)
	} else {
		if strings.TrimSpace(f.OrgID) == "" {
			f.OrgID = OrgAll
		}
		q, args = appendOrg(q, args, "s", f.OrgID)
	}
	if s := strings.TrimSpace(f.DealType); s != "" && s != model.SalesDealAll {
		deal := model.NormalizeSalesDealType(s)
		q += ` AND COALESCE(NULLIF(TRIM(s.deal_type),''),'build')=?`
		args = append(args, deal)
	}
	if s := strings.TrimSpace(f.ContractTarget); s != "" {
		q += ` AND s.contract_target=?`
		args = append(args, s)
	}
	if s := strings.TrimSpace(f.ProcurementRoute); s != "" {
		q += ` AND s.procurement_route=?`
		args = append(args, s)
	}
	if s := strings.TrimSpace(f.ContractMethod); s != "" {
		q += ` AND s.contract_method=?`
		args = append(args, s)
	}
	if s := strings.TrimSpace(f.BidEvalMethod); s != "" {
		q += ` AND s.bid_eval_method=?`
		args = append(args, s)
	}
	if s := strings.TrimSpace(f.MallContractType); s != "" {
		q += ` AND s.mall_contract_type=?`
		args = append(args, s)
	}
	if s := strings.TrimSpace(f.BizType); s != "" {
		q += ` AND s.biz_type=?`
		args = append(args, s)
	}
	if f.BudgetYear > 0 {
		q += ` AND s.budget_year=?`
		args = append(args, f.BudgetYear)
	}
	if s := strings.TrimSpace(f.BudgetStatus); s != "" {
		q += ` AND s.budget_status=?`
		args = append(args, s)
	}
	if from := model.NormalizeSalesYM(f.ExpectedFrom); from != "" {
		q += ` AND COALESCE(s.expected_ym,'') >= ?`
		args = append(args, from)
	}
	if to := model.NormalizeSalesYM(f.ExpectedTo); to != "" {
		q += ` AND COALESCE(s.expected_ym,'') <= ?`
		args = append(args, to)
	}
	if gid := strings.TrimSpace(f.GroupID); gid != "" {
		q += ` AND EXISTS (SELECT 1 FROM sales_group_members m WHERE m.group_id=? AND m.sales_id=s.sales_id)`
		args = append(args, gid)
	}
	if !f.IncludeClosed && strings.TrimSpace(f.Status) != model.SalesStatusDormant {
		q += ` AND COALESCE(s.status,'active') IN ('active','contracted','promoted')`
	} else if s := strings.TrimSpace(f.CloseReason); s != "" && f.IncludeClosed {
		q += ` AND s.close_reason=?`
		args = append(args, s)
	}
	if !f.IncludeDormant && strings.TrimSpace(f.Status) != model.SalesStatusDormant {
		q += ` AND COALESCE(s.status,'active') != 'dormant'`
	}
	if s := strings.TrimSpace(f.Status); s != "" {
		q += ` AND s.status=?`
		args = append(args, s)
	}
	if s := strings.TrimSpace(f.Stage); s != "" {
		q += ` AND s.stage=?`
		args = append(args, s)
	}
	if s := strings.TrimSpace(f.Search); s != "" {
		like := "%" + s + "%"
		q += ` AND (s.name LIKE ? OR COALESCE(s.prospect_name,'') LIKE ? OR COALESCE(cu.org_name,'') LIKE ?
			OR COALESCE(s.sales_no,'') LIKE ? OR s.sales_id LIKE ?
			OR COALESCE(s.sales_owner,'') LIKE ?
			OR EXISTS (SELECT 1 FROM sales_project_owners _so JOIN users _u ON _u.user_id=_so.user_id WHERE _so.sales_id=s.sales_id AND _u.full_name LIKE ?)
			OR EXISTS (SELECT 1 FROM sales_project_sites _ps JOIN customers _pc ON _pc.customer_id=_ps.customer_id WHERE _ps.sales_id=s.sales_id AND COALESCE(_ps.excluded,0)=0 AND _pc.org_name LIKE ?))`
		args = append(args, like, like, like, like, like, like, like, like)
	}
	if s := strings.TrimSpace(f.Owner); s != "" {
		q += ` AND (s.sales_owner=? OR s.sales_owner_id=?
			OR EXISTS (SELECT 1 FROM sales_project_owners _so WHERE _so.sales_id=s.sales_id AND _so.user_id=?)
			OR EXISTS (SELECT 1 FROM sales_project_owners _so JOIN users _u ON _u.user_id=_so.user_id WHERE _so.sales_id=s.sales_id AND _u.full_name=?))`
		args = append(args, s, s, s, s)
	}
	q, args = appendSalesPersonSQL(q, args, "s", f.PersonName, f.PersonUserID)
	if s := strings.TrimSpace(f.Customer); s != "" {
		like := "%" + s + "%"
		q += ` AND (COALESCE(s.prospect_name,'') LIKE ? OR COALESCE(cu.org_name,'') LIKE ?)`
		args = append(args, like, like)
	}
	switch strings.TrimSpace(f.AmountConfirmed) {
	case "1", "yes", "true":
		q += ` AND COALESCE(s.expected_amount_confirmed,0)=1`
	case "0", "no", "false":
		q += ` AND COALESCE(s.expected_amount_confirmed,0)=0`
	}
	if pred, arg := salesPeriodSQL(f.Period); pred != "" {
		q += pred
		args = append(args, arg...)
	}
	q += ` ORDER BY COALESCE(s.expected_ym,'') DESC, s.updated_at DESC, s.name`
	rows, err := r.db.Query(q, args...)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	items, err := scanSalesRows(rows)
	if err != nil {
		return nil, err
	}
	r.attachOwners(items)
	return items, nil
}

func salesPeriodSQL(period string) (string, []interface{}) {
	period = strings.TrimSpace(period)
	if period == "" {
		return "", nil
	}
	if len(period) == 4 {
		return ` AND COALESCE(s.expected_ym,'') LIKE ?`, []interface{}{period + "%"}
	}
	if len(period) >= 7 && period[4] == '-' && (period[5] == 'Q' || period[5] == 'q') {
		q := 0
		if len(period) >= 7 {
			q = int(period[6] - '0')
		}
		if q < 1 || q > 4 {
			return "", nil
		}
		year := period[:4]
		from := fmt.Sprintf("%s-%02d", year, (q-1)*3+1)
		to := fmt.Sprintf("%s-%02d", year, q*3)
		return ` AND COALESCE(s.expected_ym,'') >= ? AND COALESCE(s.expected_ym,'') <= ?`, []interface{}{from, to}
	}
	if len(period) >= 7 && period[4] == '-' && (period[5] == 'H' || period[5] == 'h') {
		h := 1
		if len(period) >= 7 {
			h = int(period[6] - '0')
		}
		year := period[:4]
		if h == 1 {
			return ` AND COALESCE(s.expected_ym,'') >= ? AND COALESCE(s.expected_ym,'') <= ?`, []interface{}{year + "-01", year + "-06"}
		}
		return ` AND COALESCE(s.expected_ym,'') >= ? AND COALESCE(s.expected_ym,'') <= ?`, []interface{}{year + "-07", year + "-12"}
	}
	return ` AND COALESCE(s.expected_ym,'') LIKE ?`, []interface{}{period + "%"}
}

func (r *SalesRepo) Get(id string) (*model.SalesProject, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, sql.ErrNoRows
	}
	row := r.db.QueryRow(salesSelect+` WHERE s.sales_id=?`, id)
	p, err := scanSalesRow(row)
	if err != nil {
		return nil, err
	}
	if p != nil && strings.TrimSpace(p.OrgID) == "" {
		_ = r.db.QueryRow(`SELECT TRIM(COALESCE(org_id,'')) FROM sales_projects WHERE sales_id=?`, p.SalesID).Scan(&p.OrgID)
	}
	if p != nil {
		ids, _ := r.ListOwnerIDs(p.SalesID)
		p.SalesOwnerIDs = ids
	}
	return p, nil
}

func (r *SalesRepo) Create(p *model.SalesProject) error {
	if p == nil {
		return fmt.Errorf("sales project 필요")
	}
	orgID, err := RequireInsertOrg(p.OrgID)
	if err != nil {
		return fmt.Errorf("소속 조직을 선택하세요")
	}
	p.OrgID = orgID
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("사업명을 입력하세요")
	}
	p.DealType = model.NormalizeSalesDealType(p.DealType)
	stages, err := r.StagesFor(p.DealType)
	if err != nil && len(stages) == 0 {
		return err
	}
	normalizeSalesProject(p, stages)
	p.BizType = model.NormalizeSalesBizType(p.BizType)
	p.BudgetStatus = model.NormalizeSalesBudgetStatus(p.BudgetStatus)
	if p.BudgetStatus == "" {
		p.BudgetStatus = model.SalesBudgetUnknown
	}
	if strings.TrimSpace(p.Stage) == "" || !model.IsSalesStage4(p.Stage) {
		p.Stage = model.SalesStage4Discover
	}
	p.Probability = model.SalesProbability(p)
	id, err := NextSeq(r.db, "sales_project")
	if err != nil {
		return err
	}
	p.SalesID = fmt.Sprintf("SP-%03d", id)
	if strings.TrimSpace(p.SalesNo) == "" {
		no, err := NextSalesNo(r.db, time.Now())
		if err != nil {
			return err
		}
		p.SalesNo = no
	}
	if p.Stage == model.SalesStageWon && strings.TrimSpace(p.WonAt) == "" {
		p.WonAt = time.Now().Format("2006-01-02")
	}
	histN, err := NextSeq(r.db, "sales_stage_history")
	if err != nil {
		return err
	}
	p.SalesOwner, p.SalesOwnerID = bindStaff(r.db, p.SalesOwner, p.SalesOwnerID)
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	byID, byName := stampCreatedBy()
	_, err = tx.Exec(`
		INSERT INTO sales_projects (
			sales_id, sales_no, name, is_tentative_name, tentative_name, stage, probability, probability_override,
			customer_id, prospect_name, prospect_region, customer_confirmed,
			expected_ym, expected_precision, expected_ym_confirmed,
			expected_amount, expected_amount_confirmed,
			sales_owner, sales_owner_id, competitor, lead_source, lost_reason,
			status, notes, legacy_stage, won_at, contracted_at,
			deal_type, po_no, delivered_at,
			bid_status, close_reason, rfp_received_at, win_prob, probability_final,
			awarded_amount, contract_amount, contract_target, procurement_route, contract_method,
			bid_eval_method, mall_contract_type, prev_sales_id,
			biz_type, budget_year, budget_status,
			bid_ym, revenue_ym, revenue_from, revenue_to, billing_cycle, amount_vat_included, org_id,
			created_by_user_id, created_by_name, created_via
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.SalesID, p.SalesNo, p.Name, boolToInt(p.IsTentativeName), p.TentativeName, p.Stage, p.Probability, overrideArg(p),
		nullStr(p.CustomerID), p.ProspectName, p.ProspectRegion, boolToInt(p.CustomerConfirmed),
		p.ExpectedYM, p.ExpectedPrecision, boolToInt(p.ExpectedYMConfirmed),
		p.ExpectedAmount, boolToInt(p.ExpectedAmountConfirmed),
		p.SalesOwner, nullStr(p.SalesOwnerID), p.Competitor, p.LeadSource, p.LostReason,
		p.Status, p.Notes, p.LegacyStage, p.WonAt, p.ContractedAt,
		p.DealType, p.PONo, p.DeliveredAt,
		p.BidStatus, p.CloseReason, p.RFPReceivedAt, nullIntPtr(p.WinProb), nullIntPtr(p.ProbabilityFinal),
		p.AwardedAmount, p.ContractAmount, p.ContractTarget, p.ProcurementRoute, p.ContractMethod,
		p.BidEvalMethod, p.MallContractType, p.PrevSalesID,
		p.BizType, p.BudgetYear, p.BudgetStatus,
		p.BidYM, p.RevenueYM, p.RevenueFrom, p.RevenueTo, p.BillingCycle, boolToInt(p.AmountVATIncluded), p.OrgID, byID, byName, strings.TrimSpace(p.CreatedVia))
	if err != nil {
		return err
	}
	if err := insertSalesHistory(tx, fmt.Sprintf("SH-%03d", histN), p.SalesID, "", p.Stage, "등록", "", "", ""); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	logCreate(r.db, "sales_projects", "sales_id", p.SalesID, p.Name)
	ids := p.SalesOwnerIDs
	if len(ids) == 0 && strings.TrimSpace(p.SalesOwnerID) != "" {
		ids = []string{p.SalesOwnerID}
	}
	_ = r.ReplaceSalesOwners(p.SalesID, p.SalesOwnerID, byID, ids)
	return nil
}

func (r *SalesRepo) Update(p *model.SalesProject, byName string) error {
	if p == nil || strings.TrimSpace(p.SalesID) == "" {
		return fmt.Errorf("sales_id 필요")
	}
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("사업명을 입력하세요")
	}
	old, err := r.Get(p.SalesID)
	if err != nil {
		return err
	}
	p.DealType = model.NormalizeSalesDealType(old.DealType)
	p.Stage = old.Stage
	p.BidStatus = old.BidStatus
	p.CloseReason = old.CloseReason
	p.WonAt = old.WonAt
	p.WinProb = old.WinProb
	p.ProbabilityFinal = old.ProbabilityFinal
	p.RFPReceivedAt = old.RFPReceivedAt
	stages, _ := r.StagesFor(p.DealType)
	normalizeSalesProject(p, stages)
	p.Stage = old.Stage
	p.Probability = model.SalesProbability(p)
	p.BizType = model.NormalizeSalesBizType(p.BizType)
	p.BudgetStatus = model.NormalizeSalesBudgetStatus(p.BudgetStatus)
	if p.BudgetStatus == "" {
		p.BudgetStatus = model.SalesBudgetUnknown
	}
	p.SalesOwner, p.SalesOwnerID = bindStaff(r.db, p.SalesOwner, p.SalesOwnerID)
	err = touchUpdate(r.db, "sales_projects", "sales_id", p.SalesID, p.Name, func() error {
		_, err := r.db.Exec(`
			UPDATE sales_projects SET
				name=?, is_tentative_name=?, tentative_name=?, probability=?,
				customer_id=?, prospect_name=?, prospect_region=?, customer_confirmed=?,
				expected_ym=?, expected_precision=?, expected_ym_confirmed=?,
				expected_amount=?, expected_amount_confirmed=?,
				sales_owner=?, sales_owner_id=?, competitor=?, lead_source=?, lost_reason=?,
				notes=?, contracted_at=?, po_no=?, delivered_at=?,
				contract_target=?, procurement_route=?, contract_method=?, 				bid_eval_method=?, mall_contract_type=?,
				prev_sales_id=?, biz_type=?, budget_year=?, budget_status=?,
				bid_ym=?, revenue_ym=?, revenue_from=?, revenue_to=?, billing_cycle=?, amount_vat_included=?,
				updated_at=CURRENT_TIMESTAMP
			WHERE sales_id=?`,
			p.Name, boolToInt(p.IsTentativeName), p.TentativeName, p.Probability,
			nullStr(p.CustomerID), p.ProspectName, p.ProspectRegion, boolToInt(p.CustomerConfirmed),
			p.ExpectedYM, p.ExpectedPrecision, boolToInt(p.ExpectedYMConfirmed),
			p.ExpectedAmount, boolToInt(p.ExpectedAmountConfirmed),
			p.SalesOwner, nullStr(p.SalesOwnerID), p.Competitor, p.LeadSource, p.LostReason,
			p.Notes, p.ContractedAt, p.PONo, p.DeliveredAt,
			p.ContractTarget, p.ProcurementRoute, p.ContractMethod, p.BidEvalMethod, p.MallContractType,
			p.PrevSalesID, p.BizType, p.BudgetYear, p.BudgetStatus,
			p.BidYM, p.RevenueYM, p.RevenueFrom, p.RevenueTo, p.BillingCycle, boolToInt(p.AmountVATIncluded), p.SalesID)
		return err
	})
	if err != nil {
		return err
	}
	if err := r.recordProjectChanges(old, p, byName); err != nil {
		return err
	}
	ids := p.SalesOwnerIDs
	if len(ids) == 0 && strings.TrimSpace(p.SalesOwnerID) != "" {
		ids = []string{p.SalesOwnerID}
	}
	_ = r.ReplaceSalesOwners(p.SalesID, p.SalesOwnerID, "", ids)
	return nil
}

func (r *SalesRepo) CountDependents(id string) (quotes, acts, orders int, err error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return 0, 0, 0, fmt.Errorf("sales_id 필요")
	}
	_ = r.db.QueryRow(`SELECT COUNT(*) FROM sales_quotes WHERE sales_id=?`, id).Scan(&quotes)
	_ = r.db.QueryRow(`SELECT COUNT(*) FROM sales_activities WHERE sales_id=?`, id).Scan(&acts)
	_ = r.db.QueryRow(`SELECT COUNT(*) FROM sales_orders WHERE sales_id=?`, id).Scan(&orders)
	return quotes, acts, orders, nil
}

func (r *SalesRepo) Delete(id, reason string) error {
	id = strings.TrimSpace(id)
	reason = strings.TrimSpace(reason)
	if id == "" {
		return fmt.Errorf("sales_id 필요")
	}
	if reason == "" {
		return fmt.Errorf("reason")
	}
	var linked int
	_ = r.db.QueryRow(`SELECT COUNT(*) FROM work_projects WHERE TRIM(COALESCE(sales_project_id,''))=?`, id).Scan(&linked)
	if linked > 0 {
		return fmt.Errorf("promoted")
	}
	nQ, nA, nO, _ := r.CountDependents(id)
	bundle := fmt.Sprintf(`{"sales":%s,"quotes":%s,"activities":%s,"orders":%s,"counts":{"quotes":%d,"activities":%d,"orders":%d}}`,
		rowJSON(r.db, "sales_projects", "sales_id", id),
		rowsJSON(r.db, "sales_quotes", "sales_id", id),
		rowsJSON(r.db, "sales_activities", "sales_id", id),
		rowsJSON(r.db, "sales_orders", "sales_id", id),
		nQ, nA, nO)
	_, _ = r.db.Exec(`DELETE FROM work_task_tags WHERE task_id IN (
		SELECT task_id FROM work_tasks WHERE source_type=? AND source_id IN (SELECT activity_id FROM sales_activities WHERE sales_id=?))`,
		model.WBSourceSalesActivity, id)
	_, _ = r.db.Exec(`DELETE FROM sales_activity_members WHERE activity_id IN (SELECT activity_id FROM sales_activities WHERE sales_id=?)`, id)
	if _, err := r.db.Exec(`
		DELETE FROM work_tasks
		WHERE source_type=? AND source_id IN (SELECT activity_id FROM sales_activities WHERE sales_id=?)`,
		model.WBSourceSalesActivity, id); err != nil && !strings.Contains(err.Error(), "no such table") {
		return err
	}
	if _, err := r.db.Exec(`DELETE FROM sales_quote_lines WHERE quote_id IN (SELECT quote_id FROM sales_quotes WHERE sales_id=?)`, id); err != nil &&
		!strings.Contains(err.Error(), "no such table") {
		return err
	}
	if _, err := r.db.Exec(`DELETE FROM sales_quotes WHERE sales_id=?`, id); err != nil &&
		!strings.Contains(err.Error(), "no such table") {
		return err
	}
	if _, err := r.db.Exec(`DELETE FROM sales_orders WHERE sales_id=?`, id); err != nil &&
		!strings.Contains(err.Error(), "no such table") {
		return err
	}
	if _, err := r.db.Exec(`DELETE FROM sales_activities WHERE sales_id=?`, id); err != nil &&
		!strings.Contains(err.Error(), "no such table") {
		return err
	}
	if _, err := r.db.Exec(`DELETE FROM sales_parties WHERE sales_id=?`, id); err != nil &&
		!strings.Contains(err.Error(), "no such table") {
		return err
	}
	if _, err := r.db.Exec(`DELETE FROM sales_changes WHERE sales_id=?`, id); err != nil &&
		!strings.Contains(err.Error(), "no such table") {
		return err
	}
	if _, err := r.db.Exec(`DELETE FROM sales_stage_history WHERE sales_id=?`, id); err != nil {
		return err
	}
	res, err := r.db.Exec(`DELETE FROM sales_projects WHERE sales_id=?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	logDeleteWithReason(r.db, "sales_projects", "sales_id", id, "영업 사업", bundle, reason)
	return nil
}

func (r *SalesRepo) SetContractAmount(salesID string, amount int, contractedAt, by string) error {
	salesID = strings.TrimSpace(salesID)
	if salesID == "" {
		return fmt.Errorf("sales_id 필요")
	}
	if amount < 0 {
		return fmt.Errorf("금액이 음수입니다")
	}
	p, err := r.Get(salesID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(p.Stage) != model.SalesStage4Closed || strings.TrimSpace(p.CloseReason) != model.SalesCloseContracted {
		return fmt.Errorf("영업 계약 완료 건만 금액을 넣을 수 있습니다")
	}
	at := strings.TrimSpace(contractedAt)
	if at == "" {
		at = strings.TrimSpace(p.ContractedAt)
	}
	oldAmt := strconv.Itoa(p.ContractAmount)
	return touchUpdate(r.db, "sales_projects", "sales_id", salesID, p.Name, func() error {
		tx, err := r.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.Exec(`UPDATE sales_projects SET contract_amount=?, contracted_at=?, updated_at=CURRENT_TIMESTAMP WHERE sales_id=?`,
			amount, at, salesID); err != nil {
			return err
		}
		if err := insertSalesChangeTx(tx, salesID, "contract_amount", oldAmt, strconv.Itoa(amount), by, "계약 관리에서 입력"); err != nil {
			return err
		}
		return tx.Commit()
	})
}

func (r *SalesRepo) MarkPromoted(salesID string) error {
	salesID = strings.TrimSpace(salesID)
	if salesID == "" {
		return fmt.Errorf("sales_id 필요")
	}
	p, err := r.Get(salesID)
	if err != nil {
		return err
	}
	if p.Status == model.SalesStatusPromoted {
		return nil
	}
	return touchUpdate(r.db, "sales_projects", "sales_id", salesID, p.Name, func() error {
		_, err := r.db.Exec(`
			UPDATE sales_projects SET status=?, updated_at=CURRENT_TIMESTAMP WHERE sales_id=?`,
			model.SalesStatusPromoted, salesID)
		return err
	})
}

func (r *SalesRepo) ListHistory(salesID string) ([]model.SalesStageHistory, error) {
	rows, err := r.db.Query(`
		SELECT history_id, sales_id, COALESCE(from_stage,''), to_stage, COALESCE(reason,''),
			COALESCE(changed_by,''), COALESCE(changed_by_id,''), COALESCE(changed_at,'')
		FROM sales_stage_history
		WHERE sales_id=?
		ORDER BY changed_at DESC, history_id DESC`, salesID)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	stages := r.allStageDefs()
	var items []model.SalesStageHistory
	for rows.Next() {
		var h model.SalesStageHistory
		if err := rows.Scan(&h.HistoryID, &h.SalesID, &h.FromStage, &h.ToStage, &h.Reason,
			&h.ChangedBy, &h.ChangedByID, &h.ChangedAt); err != nil {
			return nil, err
		}
		h.FromLabel = model.SalesStageDisplayLabel(h.FromStage, stages)
		h.ToLabel = model.SalesStageDisplayLabel(h.ToStage, stages)
		items = append(items, h)
	}
	return items, rows.Err()
}

func insertSalesHistory(tx *sql.Tx, historyID, salesID, from, to, reason, detail, byID, byName string) error {
	_, err := tx.Exec(`
		INSERT INTO sales_stage_history (history_id, sales_id, from_stage, to_stage, reason, detail, changed_by, changed_by_id)
		VALUES (?,?,?,?,?,?,?,?)`,
		historyID, salesID, from, to, strings.TrimSpace(reason), strings.TrimSpace(detail), strings.TrimSpace(byName), strings.TrimSpace(byID))
	return err
}

func normalizeSalesProject(p *model.SalesProject, stages []model.SalesStageDef) {
	p.Name = strings.TrimSpace(p.Name)
	p.ProspectName = strings.TrimSpace(p.ProspectName)
	p.ProspectRegion = strings.TrimSpace(p.ProspectRegion)
	p.CustomerID = strings.TrimSpace(p.CustomerID)
	p.SalesOwner = strings.TrimSpace(p.SalesOwner)
	p.SalesOwnerID = strings.TrimSpace(p.SalesOwnerID)
	p.Competitor = strings.TrimSpace(p.Competitor)
	p.LeadSource = strings.TrimSpace(p.LeadSource)
	p.LostReason = strings.TrimSpace(p.LostReason)
	p.Notes = strings.TrimSpace(p.Notes)
	p.PONo = strings.TrimSpace(p.PONo)
	p.DeliveredAt = strings.TrimSpace(p.DeliveredAt)
	p.DealType = model.NormalizeSalesDealType(p.DealType)
	p.ExpectedYM = model.NormalizeSalesYM(p.ExpectedYM)
	p.ExpectedPrecision = model.NormalizeSalesPrecision(p.ExpectedPrecision)
	p.BizType = model.NormalizeSalesBizType(p.BizType)
	model.ApplySalesPeriodAndBilling(p)
	if p.Stage == "" || !model.IsSalesStage4(p.Stage) {
		p.Stage = model.DefaultSalesStageCodeFor(p.DealType)
	}
	if def := model.FindSalesStage(stages, p.Stage); def != nil {
		p.StageLabel = def.Label
	}
	p.Probability = model.SalesProbability(p)
	if p.Status == "" {
		p.Status = model.SalesStatusActive
	}
}

func applySupplyAutoStage(p *model.SalesProject, stages []model.SalesStageDef) {
	if p == nil || !p.IsSupply() {
		return
	}
	next := model.SupplyAutoStage(p)
	if next == "" || next == p.Stage {
		return
	}
	from := model.FindSalesStage(stages, p.Stage)
	to := model.FindSalesStage(stages, next)
	if to == nil || model.IsSalesStageBackward(from, to) {
		return
	}
	p.Stage = next
	p.StageLabel = to.Label
}

func overrideArg(p *model.SalesProject) interface{} {
	if p == nil || !p.HasOverride {
		return nil
	}
	return p.OverrideValue
}

func fromCode(d *model.SalesStageDef) string {
	if d == nil {
		return ""
	}
	return d.Code
}

type salesScanner interface {
	Scan(dest ...interface{}) error
}

func scanSalesRow(row salesScanner) (*model.SalesProject, error) {
	var p model.SalesProject
	var override, winProb, probFinal sql.NullInt64
	var tentative, custConf, ymConf, amtConf, vatInc int
	err := row.Scan(
		&p.SalesID, &p.Name, &tentative, &p.TentativeName, &p.Stage, &p.Probability, &override,
		&p.CustomerID, &p.ProspectName, &p.ProspectRegion, &custConf,
		&p.ExpectedYM, &p.ExpectedPrecision, &ymConf,
		&p.ExpectedAmount, &amtConf,
		&p.SalesOwner, &p.SalesOwnerID, &p.Competitor, &p.LeadSource, &p.LostReason,
		&p.Status, &p.Notes, &p.LegacyStage, &p.WonAt, &p.ContractedAt,
		&p.DealType, &p.PONo, &p.DeliveredAt,
		&p.SalesNo, &p.BidStatus, &p.CloseReason, &p.RFPReceivedAt, &winProb, &probFinal,
		&p.AwardedAmount, &p.ContractAmount,
		&p.ContractTarget, &p.ProcurementRoute, &p.ContractMethod, &p.BidEvalMethod, &p.MallContractType,
		&p.DropReasonCode, &p.DropReason, &p.DroppedAt, &p.DroppedBy, &p.DroppedFromStage, &p.PrevSalesID,
		&p.BizType, &p.BudgetYear, &p.BudgetStatus, &p.DormantUntil, &p.DormantReason, &p.DormantAt, &p.DormantBy,
		&p.BidYM, &p.RevenueYM, &p.RevenueFrom, &p.RevenueTo, &p.BillingCycle, &vatInc,
		&p.CreatedAt, &p.UpdatedAt, &p.CreatedByUserID, &p.CreatedByName, &p.CustomerName,
		&p.OrgID, &p.OrgLabel, &p.CreatedVia,
	)
	if err != nil {
		return nil, err
	}
	p.IsTentativeName = tentative != 0
	p.CustomerConfirmed = custConf != 0
	p.ExpectedYMConfirmed = ymConf != 0
	p.ExpectedAmountConfirmed = amtConf != 0
	p.AmountVATIncluded = vatInc != 0
	if override.Valid {
		p.HasOverride = true
		p.OverrideValue = int(override.Int64)
	}
	if winProb.Valid {
		n := int(winProb.Int64)
		p.WinProb = &n
	}
	if probFinal.Valid {
		n := int(probFinal.Int64)
		p.ProbabilityFinal = &n
	}
	return &p, nil
}

func scanSalesRows(rows *sql.Rows) ([]model.SalesProject, error) {
	var items []model.SalesProject
	for rows.Next() {
		p, err := scanSalesRow(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *p)
	}
	return items, rows.Err()
}

// FillCustomerSalesView 고객 목록에 진행 중 사업 수·누적 수주액·마지막 활동일. §46.3
func (r *SalesRepo) FillCustomerSalesView(items []model.CustomerListItem) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, 0, len(items))
	idx := map[string][]int{}
	for i, it := range items {
		id := strings.TrimSpace(it.CustomerID)
		if id == "" {
			continue
		}
		if _, ok := idx[id]; !ok {
			ids = append(ids, id)
		}
		idx[id] = append(idx[id], i)
	}
	if len(ids) == 0 {
		return nil
	}
	ph := strings.Repeat("?,", len(ids))
	ph = ph[:len(ph)-1]
	args := make([]interface{}, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	q := `
		SELECT customer_id,
		       SUM(CASE WHEN status='active' AND stage NOT IN ('won','lost') THEN 1 ELSE 0 END),
		       SUM(CASE WHEN stage='won' THEN COALESCE(expected_amount,0) ELSE 0 END)
		  FROM sales_projects
		 WHERE customer_id IN (` + ph + `)
		 GROUP BY customer_id`
	rows, err := r.db.Query(q, args...)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return nil
		}
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var open, won int
		if err := rows.Scan(&id, &open, &won); err != nil {
			return err
		}
		for _, i := range idx[id] {
			items[i].SalesOpenCount = open
			items[i].SalesWonAmount = won
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	actQ := `
		SELECT s.customer_id, MAX(a.activity_date)
		  FROM sales_activities a
		  JOIN sales_projects s ON s.sales_id = a.sales_id
		 WHERE s.customer_id IN (` + ph + `)
		 GROUP BY s.customer_id`
	arows, err := r.db.Query(actQ, args...)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return nil
		}
		return err
	}
	defer arows.Close()
	for arows.Next() {
		var id, day string
		if err := arows.Scan(&id, &day); err != nil {
			return err
		}
		for _, i := range idx[id] {
			items[i].SalesLastActivity = strings.TrimSpace(day)
		}
	}
	return arows.Err()
}
