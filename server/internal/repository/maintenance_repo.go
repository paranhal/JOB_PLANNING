package repository

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"customer-support/internal/appclock"
	"customer-support/internal/model"
)

type MaintenanceRepo struct {
	db  *sql.DB
	Now func() time.Time // 테스트용 시계. nil 이면 time.Now
}

func NewMaintenanceRepo(db *sql.DB) *MaintenanceRepo {
	return &MaintenanceRepo{db: db}
}

func (r *MaintenanceRepo) DB() *sql.DB {
	if r == nil {
		return nil
	}
	return r.db
}

func randomID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

const maintenancePlanCols = `plan_id, plan_year, COALESCE(title,''), status,
		       IFNULL(created_at,''), IFNULL(updated_at,''), COALESCE(org_id,'')`

func scanMaintenancePlan(scan func(dest ...any) error) (*model.MaintenancePlan, error) {
	var p model.MaintenancePlan
	err := scan(&p.PlanID, &p.PlanYear, &p.Title, &p.Status, &p.CreatedAt, &p.UpdatedAt, &p.OrgID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *MaintenanceRepo) ListPlans() ([]model.MaintenancePlan, error) {
	return r.ListPlansInOrg(OrgAll)
}

func (r *MaintenanceRepo) ListPlansInOrg(orgID string) ([]model.MaintenancePlan, error) {
	q := `SELECT ` + maintenancePlanCols + ` FROM maintenance_plans WHERE 1=1`
	q, args := appendOrg(q, nil, "", orgIDForFilter(orgID))
	q += ` ORDER BY plan_year DESC`
	rows, err := r.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.MaintenancePlan
	for rows.Next() {
		p, err := scanMaintenancePlan(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (r *MaintenanceRepo) GetPlan(planID string) (*model.MaintenancePlan, error) {
	return scanMaintenancePlan(r.db.QueryRow(`
		SELECT `+maintenancePlanCols+`
		FROM maintenance_plans WHERE plan_id = ?`, planID).Scan)
}

func (r *MaintenanceRepo) GetPlanByYear(year int) (*model.MaintenancePlan, error) {
	return r.GetPlanByYearInOrg(model.OrgIDLibrary, year)
}

func (r *MaintenanceRepo) GetPlanByYearInOrg(orgID string, year int) (*model.MaintenancePlan, error) {
	q := `SELECT ` + maintenancePlanCols + ` FROM maintenance_plans WHERE plan_year = ?`
	args := []any{year}
	q, args = appendOrg(q, args, "", orgIDForFilter(orgID))
	return scanMaintenancePlan(r.db.QueryRow(q, args...).Scan)
}

func (r *MaintenanceRepo) CreatePlan(year int, title string) (*model.MaintenancePlan, error) {
	return r.CreatePlanForOrg(model.OrgIDLibrary, year, title)
}

func (r *MaintenanceRepo) CreatePlanForOrg(orgID string, year int, title string) (*model.MaintenancePlan, error) {
	orgID, err := RequireInsertOrg(orgID)
	if err != nil {
		return nil, fmt.Errorf("조직을 선택한 뒤 계획을 만드세요")
	}
	existing, err := r.GetPlanByYearInOrg(orgID, year)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, fmt.Errorf("%d년 계획이 이미 있습니다", year)
	}
	id := randomID("mpl_")
	_, err = r.db.Exec(`
		INSERT INTO maintenance_plans (plan_id, plan_year, title, status, org_id, updated_at)
		VALUES (?, ?, ?, 'draft', ?, CURRENT_TIMESTAMP)`, id, year, title, orgID)
	if err != nil {
		return nil, err
	}
	return r.GetPlan(id)
}

func (r *MaintenanceRepo) SetPlanStatus(planID, status string) error {
	switch status {
	case "draft", "approved", "archived":
	default:
		return fmt.Errorf("상태 값이 올바르지 않습니다")
	}
	_, err := r.db.Exec(`UPDATE maintenance_plans SET status = ?, updated_at = CURRENT_TIMESTAMP WHERE plan_id = ?`, status, planID)
	return err
}

func (r *MaintenanceRepo) nowTime() time.Time {
	if r != nil && r.Now != nil {
		return r.Now()
	}
	return appclock.Now()
}

func (r *MaintenanceRepo) DeletePlan(planID string) error {
	if err := r.guardPlanDelete(planID); err != nil {
		return err
	}
	if err := r.deleteVisitsLogged(`plan_id = ?`, planID); err != nil {
		return err
	}
	_, err := r.db.Exec(`DELETE FROM maintenance_plans WHERE plan_id = ?`, planID)
	return err
}

// visitSelectColumns 방문 목록 공통 컬럼 (scanVisits와 순서를 맞춘다)
const visitSelectColumns = `
		SELECT v.visit_id, v.plan_id, v.visit_date, v.customer_id,
		       COALESCE(c.org_name,''), COALESCE(cfg.short_name, c.org_name),
		       v.sort_order, v.auto_generated, v.entry_category, COALESCE(v.notes,''),
		       COALESCE(v.assignee,''), COALESCE(v.product_type,''),
		       COALESCE(v.completed,0), COALESCE(v.completed_date,''),
		       COALESCE(v.project_id,''), COALESCE(p.name,''), COALESCE(v.dup_reason,''),
		       COALESCE(v.round_no,1), COALESCE(v.work_group_id,''), COALESCE(wg.name,''),
		       COALESCE(v.start_time,''), COALESCE(v.end_time,''), COALESCE(v.travel_min,0), COALESCE(v.duration_min,0)
		FROM maintenance_visits v
		JOIN customers c ON c.customer_id = v.customer_id
		LEFT JOIN maintenance_site_config cfg ON cfg.customer_id = v.customer_id
		LEFT JOIN work_projects p ON p.project_id = v.project_id
		LEFT JOIN work_groups wg ON wg.group_id = v.work_group_id`

// ListOpenByCustomer 그 기관의 미완료 정기점검 방문. §64.2
func (r *MaintenanceRepo) ListOpenByCustomer(orgID, customerID string) ([]model.MaintenanceVisit, error) {
	customerID = strings.TrimSpace(customerID)
	if customerID == "" {
		return nil, nil
	}
	orgFrag, orgArgs, err := AppendOrgSQL("c", orgID)
	if err != nil {
		return nil, err
	}
	q := visitSelectColumns + `
		WHERE v.customer_id=? AND COALESCE(v.completed,0)=0` + orgFrag + `
		ORDER BY v.visit_date, v.sort_order`
	args := append([]interface{}{customerID}, orgArgs...)
	rows, err := r.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanVisits(rows)
}

// AssignOpenVisit 미완료 방문의 날짜·담당자를 넣는다. §64.5
func (r *MaintenanceRepo) AssignOpenVisit(visitID, date, assignee string) error {
	visitID = strings.TrimSpace(visitID)
	if visitID == "" {
		return fmt.Errorf("방문 ID가 없습니다")
	}
	date = strings.TrimSpace(date)
	if date != "" {
		if err := r.SetVisitDate(visitID, date); err != nil {
			return err
		}
	}
	assignee = strings.TrimSpace(assignee)
	if assignee == "" {
		return nil
	}
	name, uid := bindStaff(r.db, assignee, "")
	oldName, oldUID := readAssigneePair(r.db, "maintenance_visits", "visit_id", visitID, "assignee", "assignee_user_id")
	_, err := r.db.Exec(`UPDATE maintenance_visits SET assignee=?, assignee_user_id=? WHERE visit_id=? AND COALESCE(completed,0)=0`,
		name, uid, visitID)
	if err != nil {
		return err
	}
	stampAssignedIfChanged(r.db, "maintenance_visits", "visit_id", visitID, oldName, oldUID, name, uid)
	r.invalidateOpenUnassignedSlotsCache()
	return nil
}

func (r *MaintenanceRepo) ListVisits(planID string) ([]model.MaintenanceVisit, error) {
	rows, err := r.db.Query(visitSelectColumns+`
		WHERE v.plan_id = ?
		ORDER BY v.visit_date, v.sort_order, cfg.short_name`, planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanVisits(rows)
}

func scanVisits(rows *sql.Rows) ([]model.MaintenanceVisit, error) {
	var out []model.MaintenanceVisit
	for rows.Next() {
		var v model.MaintenanceVisit
		var auto, completed int
		if err := rows.Scan(&v.VisitID, &v.PlanID, &v.VisitDate, &v.CustomerID,
			&v.OrgName, &v.ShortName, &v.SortOrder, &auto, &v.EntryCategory, &v.Notes,
			&v.Assignee, &v.ProductType, &completed, &v.CompletedDate,
			&v.ProjectID, &v.ProjectName, &v.DupReason, &v.RoundNo, &v.WorkGroupID, &v.WorkGroupName,
			&v.StartTime, &v.EndTime, &v.TravelMin, &v.DurationMin); err != nil {
			return nil, err
		}
		v.AutoGenerated = auto == 1
		v.Completed = completed == 1
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r *MaintenanceRepo) ListVisitsByMonth(planID string, year, month int) ([]model.MaintenanceVisit, error) {
	from, to := monthDateBounds(year, month)
	rows, err := r.db.Query(visitSelectColumns+`
		WHERE v.plan_id = ? AND v.visit_date >= ? AND v.visit_date < ?
		ORDER BY v.visit_date, v.sort_order`, planID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanVisits(rows)
}

func (r *MaintenanceRepo) ListVisitsCoveringMonth(planID string, year, month int) ([]model.MaintenanceVisit, error) {
	from, to := monthDateBounds(year, month)
	rows, err := r.db.Query(visitSelectColumns+`
		WHERE v.plan_id = ? AND (
			(v.visit_date >= ? AND v.visit_date < ?)
			OR (v.completed_date >= ? AND v.completed_date < ?)
		)
		ORDER BY v.visit_date, v.sort_order`, planID, from, to, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanVisits(rows)
}

func monthDateBounds(year, month int) (from, to string) {
	from = fmt.Sprintf("%04d-%02d-01", year, month)
	if month == 12 {
		return from, fmt.Sprintf("%04d-01-01", year+1)
	}
	return from, fmt.Sprintf("%04d-%02d-01", year, month+1)
}

func (r *MaintenanceRepo) CountDatedVisits(planID string) (total, done int, err error) {
	err = r.db.QueryRow(`
		SELECT COUNT(*), COALESCE(SUM(CASE WHEN COALESCE(completed,0)=1 THEN 1 ELSE 0 END),0)
		FROM maintenance_visits
		WHERE plan_id=? AND length(trim(COALESCE(visit_date,''))) >= 10`, planID).Scan(&total, &done)
	return total, done, err
}

func (r *MaintenanceRepo) FirstVisitMonth(planID string, year int) int {
	var d string
	err := r.db.QueryRow(`
		SELECT MIN(visit_date) FROM maintenance_visits
		WHERE plan_id=? AND visit_date LIKE ? AND length(trim(visit_date)) >= 10`,
		planID, fmt.Sprintf("%04d-%%", year)).Scan(&d)
	if err != nil || len(d) < 7 {
		return 1
	}
	var m int
	if _, err := fmt.Sscanf(d[5:7], "%d", &m); err != nil || m < 1 || m > 12 {
		return 1
	}
	return m
}

// ListVisitsBetween 기간 안의 모든 계획 방문 (업무 등록 화면의 정기점검 카드용)
func (r *MaintenanceRepo) ListVisitsBetween(from, to string) ([]model.MaintenanceVisit, error) {
	rows, err := r.db.Query(visitSelectColumns+`
		WHERE v.visit_date >= ? AND v.visit_date <= ?
		ORDER BY v.visit_date, v.sort_order`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanVisits(rows)
}

// GetVisit 방문 1건
func (r *MaintenanceRepo) GetVisit(visitID string) (*model.MaintenanceVisit, error) {
	rows, err := r.db.Query(visitSelectColumns+` WHERE v.visit_id=?`, visitID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list, err := scanVisits(rows)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	v := list[0]
	return &v, nil
}

func (r *MaintenanceRepo) DeleteAutoVisits(planID string) (deleted, skipped int, err error) {
	return r.deleteAutoVisitsFiltered(planID, "", false)
}

// DeleteAutoVisitsInMonth 그 달의 오늘 이후 미완료 자동생성분만 지운다. §34.4.5
func (r *MaintenanceRepo) DeleteAutoVisitsInMonth(planID string, year, month int) (deleted, skipped int, err error) {
	return r.deleteAutoVisitsFiltered(planID, model.MonthPrefix(year, month), true)
}

func (r *MaintenanceRepo) deleteAutoVisitsFiltered(planID, monthPrefix string, useTodayProtect bool) (deleted, skipped int, err error) {
	q := `SELECT visit_id, visit_date, COALESCE(completed,0) FROM maintenance_visits WHERE plan_id = ? AND auto_generated = 1`
	args := []interface{}{planID}
	if monthPrefix != "" {
		q += ` AND visit_date LIKE ?`
		args = append(args, monthPrefix+"%")
	}
	rows, err := r.db.Query(q, args...)
	if err != nil {
		return 0, 0, err
	}
	type row struct {
		id, date string
		done     int
	}
	var list []row
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.id, &x.date, &x.done); err != nil {
			rows.Close()
			return 0, 0, err
		}
		list = append(list, x)
	}
	rows.Close()
	now := r.nowTime()
	for _, x := range list {
		protect := model.VisitDeleteProtected(x.date, now)
		if useTodayProtect {
			protect = model.VisitAutoReassignProtected(x.date, now)
		}
		if x.done == 1 || protect {
			skipped++
			continue
		}
		var err error
		if useTodayProtect {
			err = r.removeVisitRow(x.id)
		} else {
			err = r.DeleteVisit(x.id)
		}
		if err != nil {
			if errors.Is(err, ErrVisitDeleteProtected) {
				skipped++
				continue
			}
			return deleted, skipped, err
		}
		deleted++
	}
	return deleted, skipped, nil
}

func (r *MaintenanceRepo) deleteVisitsLogged(where string, args ...interface{}) error {
	rows, err := r.db.Query(`SELECT visit_id FROM maintenance_visits WHERE `+where, args...)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := r.DeleteVisit(id); err != nil {
			return err
		}
	}
	return nil
}

func (r *MaintenanceRepo) InsertVisit(planID, visitDate, customerID string, sortOrder, autoGen int, entryCategory, notes string) error {
	return r.InsertVisitFull(model.MaintenanceVisit{
		PlanID: planID, VisitDate: visitDate, CustomerID: customerID,
		SortOrder: sortOrder, AutoGenerated: autoGen == 1,
		EntryCategory: entryCategory, Notes: notes,
	})
}

// InsertVisitFull 담당자·점검대상·완료여부까지 지정해 방문을 넣는다.
func (r *MaintenanceRepo) InsertVisitFull(v model.MaintenanceVisit) error {
	_, err := r.InsertVisitFullID(v)
	return err
}

// InsertVisitFullID InsertVisitFull 과 같고 생성된 visit_id 를 돌려준다.
func (r *MaintenanceRepo) InsertVisitFullID(v model.MaintenanceVisit) (string, error) {
	id := v.VisitID
	if id == "" {
		id = randomID("mvs_")
	}
	v.VisitID = id
	auto := 0
	if v.AutoGenerated {
		auto = 1
	}
	completed := 0
	completedDate := ""
	if v.Completed {
		completed = 1
		completedDate = v.DoneOn()
	}
	if v.EntryCategory == "" {
		v.EntryCategory = "normal"
	}
	if err := r.checkPlanYear(v.PlanID, v.VisitDate); err != nil { // 95-285
		return "", err
	}
	if strings.TrimSpace(v.ProjectID) == "" {
		v.ProjectID = resolveStoredProjectID(r.db, v.CustomerID, v.ProductType, model.ScopeWorkMaintenance)
	}
	r.applyVisitGroupAndDefaults(&v)
	autoRound := v.RoundNo <= 0
	if autoRound {
		v.RoundNo = r.nextRoundNo(v.PlanID, v.CustomerID, v.ProductType, v.VisitDate, "", v.ProjectID)
	}
	if err := r.guardVisitRound(v, "", autoRound, true); err != nil {
		return "", err
	}
	name, uid := bindStaff(r.db, v.Assignee, "")
	v.Assignee = name
	_, err := r.db.Exec(`
		INSERT INTO maintenance_visits
		(visit_id, plan_id, visit_date, customer_id, sort_order, auto_generated, entry_category, notes,
		 assignee, assignee_user_id, product_type, completed, completed_date, project_id, dup_reason, is_test,
		 round_no, work_group_id)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, v.PlanID, v.VisitDate, v.CustomerID, v.SortOrder, auto, v.EntryCategory, nullIfEmpty(v.Notes),
		nullIfEmpty(v.Assignee), nullIfEmpty(uid), nullIfEmpty(v.ProductType), completed, nullIfEmpty(completedDate),
		nullIfEmpty(v.ProjectID), v.DupReason, stampIsTest(), v.VisitRound(), nullIfEmpty(v.WorkGroupID))
	if err == nil && strings.TrimSpace(v.Assignee) != "" {
		stampAssigned(r.db, "maintenance_visits", "visit_id", id)
	}
	if err == nil {
		v.VisitID = id
		_ = r.syncVisitAssigneeRows(v)
		r.invalidateOpenUnassignedSlotsCache()
	}
	return id, err
}

// UpdateVisit 방문 일정·담당자·점검대상 등을 수정한다.
func (r *MaintenanceRepo) UpdateVisit(v model.MaintenanceVisit) error {
	if v.VisitID == "" {
		return fmt.Errorf("방문 ID가 없습니다")
	}
	if v.VisitDate == "" || v.CustomerID == "" {
		return fmt.Errorf("날짜와 고객을 선택하세요")
	}
	// 95-285: 날짜가 바뀌면 v.PlanID(호출자가 해석한 계획)의 연도가 맞아야 한다. 날짜를 그대로 두는 저장은 기존 계획을 지킨다.
	var oldPlan, oldDate string
	var wasDone int
	if err := r.db.QueryRow(`SELECT plan_id, visit_date, COALESCE(completed,0) FROM maintenance_visits WHERE visit_id=?`, v.VisitID).Scan(&oldPlan, &oldDate, &wasDone); err != nil {
		return fmt.Errorf("방문을 찾을 수 없습니다")
	}
	if strings.TrimSpace(v.VisitDate) == strings.TrimSpace(oldDate) || strings.TrimSpace(v.PlanID) == "" {
		v.PlanID = oldPlan
	}
	if strings.TrimSpace(v.VisitDate) != strings.TrimSpace(oldDate) {
		if err := r.checkPlanYear(v.PlanID, v.VisitDate); err != nil {
			return err
		}
		if v.PlanID != oldPlan {
			if wasDone != 0 {
				return ErrCompletedYearMove
			}
			var same int
			if err := r.db.QueryRow(`SELECT COUNT(*) FROM maintenance_plans a JOIN maintenance_plans b ON COALESCE(a.org_id,'')=COALESCE(b.org_id,'') WHERE a.plan_id=? AND b.plan_id=?`, oldPlan, v.PlanID).Scan(&same); err != nil || same == 0 {
				return fmt.Errorf("다른 조직의 계획으로는 옮길 수 없습니다")
			}
		}
	}
	autoRound := v.RoundNo <= 0
	if autoRound {
		v.RoundNo = r.nextRoundNo(v.PlanID, v.CustomerID, v.ProductType, v.VisitDate, v.VisitID)
	}
	r.applyVisitGroupAndDefaults(&v)
	if err := r.guardVisitRound(v, v.VisitID, autoRound, false); err != nil {
		return err
	}
	if v.EntryCategory == "" {
		v.EntryCategory = "normal"
	}
	completed := 0
	completedDate := ""
	if v.Completed {
		completed = 1
		completedDate = v.DoneOn()
	}
	if err := r.clearVisitSlotConflict(v.PlanID, v.VisitDate, v.CustomerID, v.ProductType, v.VisitID, v.VisitRound()); err != nil {
		return err
	}
	if strings.TrimSpace(v.ProjectID) == "" {
		v.ProjectID = resolveStoredProjectID(r.db, v.CustomerID, v.ProductType, model.ScopeWorkMaintenance)
	}
	name, uid := bindStaff(r.db, v.Assignee, "")
	v.Assignee = name
	before := rowJSON(r.db, "maintenance_visits", "visit_id", v.VisitID)
	oldName, oldUID := readAssigneePair(r.db, "maintenance_visits", "visit_id", v.VisitID, "assignee", "assignee_user_id")
	res, err := r.db.Exec(`
		UPDATE maintenance_visits SET
			plan_id=?, visit_date=?, customer_id=?, entry_category=?, notes=?,
			assignee=?, assignee_user_id=?, product_type=?, completed=?, completed_date=?, project_id=?, dup_reason=?,
			round_no=?, work_group_id=?,
			start_time=?, end_time=?, travel_min=?, duration_min=?
		WHERE visit_id=?`,
		v.PlanID, v.VisitDate, v.CustomerID, v.EntryCategory, nullIfEmpty(v.Notes),
		nullIfEmpty(v.Assignee), nullIfEmpty(uid), nullIfEmpty(v.ProductType),
		completed, nullIfEmpty(completedDate), nullIfEmpty(v.ProjectID), v.DupReason,
		v.VisitRound(), nullIfEmpty(v.WorkGroupID),
		strings.TrimSpace(v.StartTime), strings.TrimSpace(v.EndTime),
		v.TravelMin, v.DurationMin, v.VisitID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("방문을 찾을 수 없습니다")
	}
	logUpdate(r.db, "maintenance_visits", "visit_id", v.VisitID, v.VisitDate, before)
	stampAssignedIfChanged(r.db, "maintenance_visits", "visit_id", v.VisitID, oldName, oldUID, v.Assignee, uid)
	_ = r.syncVisitAssigneeRows(v)
	if v.PlanID != oldPlan {
		r.TouchPlanUpdated(oldPlan)
		r.TouchPlanUpdated(v.PlanID)
	}
	r.invalidateOpenUnassignedSlotsCache()
	return nil
}

// clearVisitSlotConflict 옮기려는 날짜에 같은 기관·점검대상이 있으면 그 건(다른 ID)을 지워 1건만 남긴다.
func (r *MaintenanceRepo) clearVisitSlotConflict(planID, visitDate, customerID, product, keepID string, roundNo int) error {
	planID = strings.TrimSpace(planID)
	visitDate = strings.TrimSpace(visitDate)
	customerID = strings.TrimSpace(customerID)
	keepID = strings.TrimSpace(keepID)
	if roundNo < 1 {
		roundNo = 1
	}
	if planID == "" || visitDate == "" || customerID == "" || keepID == "" {
		return nil
	}
	rows, err := r.db.Query(`
		SELECT visit_id FROM maintenance_visits
		WHERE plan_id=? AND visit_date=? AND customer_id=?
		  AND COALESCE(product_type,'') = COALESCE(?, '')
		  AND COALESCE(round_no,1)=?
		  AND visit_id != ?`,
		planID, visitDate, customerID, strings.TrimSpace(product), roundNo, keepID)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if err := r.DeleteVisit(id); err != nil {
			if err == ErrVisitDeleteProtected {
				return fmt.Errorf("당월·이전 달 방문과 겹쳐 옮길 수 없습니다")
			}
			return err
		}
	}
	return nil
}

// CollapseDuplicateMonthVisits 같은 달·같은 기관·같은 점검 슬롯(제품/회차)은 1건만 남긴다.
// 완료 건은 항상 Keep. 둘 다 미완료면 방문일이 빠른 쪽. 미완료·기록 없는 Drop 은 당월 보호와 무관하게 지운다.
func (r *MaintenanceRepo) CollapseDuplicateMonthVisits(planID string, year, month int) (deleted, skipped int, err error) {
	drops, err := r.ListDuplicateDrops(planID, year, month)
	if err != nil {
		return 0, 0, err
	}
	for _, d := range drops {
		if !d.Deletable() {
			skipped++
			continue
		}
		if delErr := r.deleteVisitAllowProtectedDuplicate(d.Drop.VisitID, true); delErr != nil {
			return deleted, skipped, delErr
		}
		deleted++
	}
	return deleted, skipped, nil
}

func pickBetterMonthVisit(a, b model.MaintenanceVisit) (keep, lose model.MaintenanceVisit) {
	if a.Completed != b.Completed {
		if a.Completed {
			return a, b
		}
		return b, a
	}
	if !a.Completed && !b.Completed && a.VisitDate != b.VisitDate {
		if a.VisitDate < b.VisitDate {
			return a, b
		}
		return b, a
	}
	score := func(v model.MaintenanceVisit) int {
		s := 0
		if strings.TrimSpace(v.ProductType) != "" {
			s += 10
		}
		if !v.AutoGenerated {
			s += 5
		}
		return s
	}
	if score(b) > score(a) || (score(b) == score(a) && b.VisitDate > a.VisitDate) {
		return b, a
	}
	return a, b
}

// ListUnassignedMonthSlots 주기는 도래했는데 그 달에 방문 일정이 없는 사이트×점검대상.
func (r *MaintenanceRepo) ListUnassignedMonthSlots(planID string, year, month int) ([]model.UnassignedMonthSlot, error) {
	configs, err := r.ListSiteConfigs()
	if err != nil {
		return nil, err
	}
	visits, err := r.ListVisitsByMonth(planID, year, month)
	if err != nil {
		return nil, err
	}
	return listUnassignedMonthSlotsFrom(r.ScopeForPlan(planID, configs), visits, year, month), nil
}

func listUnassignedMonthSlotsFrom(configs []model.MaintenanceSiteConfig, visits []model.MaintenanceVisit, year, month int) []model.UnassignedMonthSlot {
	prefix := fmt.Sprintf("%d-%02d-", year, month)
	cfgBy := map[string]model.MaintenanceSiteConfig{}
	for _, cfg := range configs {
		cfgBy[cfg.CustomerID] = cfg
	}
	unit := model.UnitResolver(configs)
	covered := map[string]map[string]map[int]bool{}
	for _, v := range visits {
		if year > 0 && month > 0 && !strings.HasPrefix(v.VisitDate, prefix) {
			continue
		}
		uk := unit(v.CustomerID, v.ProjectID, v.ProductType)
		if covered[uk] == nil {
			covered[uk] = map[string]map[int]bool{}
		}
		cat := cfgBy[v.CustomerID].Products
		key := model.VisitProductSlotKeyFor(v.ProductType, cat)
		if covered[uk][key] == nil {
			covered[uk][key] = map[int]bool{}
		}
		covered[uk][key][v.VisitRound()] = true
	}
	var out []model.UnassignedMonthSlot
	for _, cfg := range configs {
		need := cfg.SiteRounds()
		slots := model.SiteDueProductSlots(cfg, month)
		have := covered[cfg.UnitKey()]
		genericN := 0
		if have != nil {
			genericN = len(have["generic"])
		}
		for _, s := range slots {
			n := 0
			if have != nil {
				n = len(have[s.SlotKey])
			}
			if n >= need {
				continue
			}
			if genericN >= need && s.SlotKey != "generic" {
				genericN = 0
				continue
			}
			out = append(out, s)
		}
	}
	return out
}

// AutoGenerateDailyLimit 자동 초안 하루 배치 상한. 설정이 없거나 잘못되면 4.
func (r *MaintenanceRepo) AutoGenerateDailyLimit() int {
	var v string
	err := r.db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`,
		SettingMaintenanceAutoDailyLimit).Scan(&v)
	if err != nil {
		return DefaultMaintenanceAutoDailyLimit
	}
	n, convErr := strconv.Atoi(strings.TrimSpace(v))
	if convErr != nil || n < 1 {
		return DefaultMaintenanceAutoDailyLimit
	}
	return n
}

// HasVisitInCalendarQuarter 달력 분기 안 같은 기관·점검대상 방문이 있는지(D-74).
func (r *MaintenanceRepo) HasVisitInCalendarQuarter(planID, customerID, product string, year, quarter int) bool {
	from, to := model.QuarterDateBounds(year, quarter)
	if from == "" {
		return false
	}
	rows, err := r.db.Query(`
		SELECT COALESCE(product_type,'') FROM maintenance_visits
		WHERE plan_id=? AND customer_id=? AND length(trim(COALESCE(visit_date,'')))>=10
		  AND visit_date>=? AND visit_date<=?`,
		planID, customerID, from, to)
	return r.scanVisitProductMatch(rows, err, customerID, product)
}

func (r *MaintenanceRepo) HasVisitInCyclePeriod(planID, customerID, product string, year int, p model.CyclePeriod) bool {
	from, to := model.PeriodDateBounds(year, p)
	if from == "" {
		return false
	}
	rows, err := r.db.Query(`
		SELECT COALESCE(product_type,'') FROM maintenance_visits
		WHERE plan_id=? AND customer_id=? AND length(trim(COALESCE(visit_date,'')))>=10
		  AND visit_date>=? AND visit_date<=?`,
		planID, customerID, from, to)
	return r.scanVisitProductMatch(rows, err, customerID, product)
}

// HasQuarterSkip 해당 분기 슬롯을 건너뛰기로 했는지.
func (r *MaintenanceRepo) HasQuarterSkip(planID, customerID, slotKey string, year, quarter int) bool {
	skip, err := r.quarterSkipSet(planID, year, quarter)
	if err != nil || skip == nil {
		return false
	}
	return skip[strings.TrimSpace(customerID)+"|"+strings.TrimSpace(slotKey)]
}

// HasVisitInMonth 해당 달·기관(·점검대상)에 방문이 있는지.
// product 가 있으면 슬롯 키(klas/rfid/generic)로 대상별로 판정한다.
func (r *MaintenanceRepo) HasVisitInMonth(planID, customerID string, year, month int, product string, projectID ...string) bool {
	prefix := model.MonthPrefix(year, month) + "%"
	pj := optProject(projectID)
	rows, err := r.db.Query(`
		SELECT COALESCE(product_type,'') FROM maintenance_visits
		WHERE plan_id=? AND customer_id=? AND visit_date LIKE ?
		  AND (?='' OR COALESCE(project_id,'')='' OR project_id=?)`,
		planID, customerID, prefix, pj, pj)
	return r.scanVisitProductMatch(rows, err, customerID, product)
}

func (r *MaintenanceRepo) scanVisitProductMatch(rows *sql.Rows, err error, customerID, product string) bool {
	if err != nil || rows == nil {
		return false
	}
	defer rows.Close()
	catalog := r.slotCatalogForCustomer(customerID)
	want := strings.TrimSpace(product)
	wantKey := ""
	if want != "" {
		wantKey = model.VisitProductSlotKeyFor(want, catalog)
	}
	any := false
	for rows.Next() {
		var pt string
		if err := rows.Scan(&pt); err != nil {
			return false
		}
		any = true
		if wantKey == "" {
			continue
		}
		key := model.VisitProductSlotKeyFor(pt, catalog)
		if key == wantKey || key == "generic" {
			return true
		}
	}
	if wantKey != "" {
		return false
	}
	return any
}

// MonthDuplicate 같은 계획·고객·제품군이 그 달에 이미 있으면 알려 준다.
func (r *MaintenanceRepo) MonthDuplicate(planID, customerID, productType, visitDate, exceptVisitID string) (*model.MaintenanceVisit, error) {
	planID, customerID, visitDate = strings.TrimSpace(planID), strings.TrimSpace(customerID), strings.TrimSpace(visitDate)
	if planID == "" || customerID == "" || len(visitDate) < 7 {
		return nil, nil
	}
	return r.PeriodRoundDuplicate(planID, customerID, productType, visitDate, exceptVisitID, 1)
}

// MonthDupError 같은 달·같은 고객·같은 제품군 방문이 이미 있다.
type MonthDupError struct {
	Existing *model.MaintenanceVisit
}

func (e MonthDupError) Error() string {
	if e.Existing == nil {
		return "그달에 이미 있습니다"
	}
	st := "예정"
	if e.Existing.Completed {
		st = "방문완료"
	}
	d := strings.TrimSpace(e.Existing.VisitDate)
	mon, md := d, d
	if len(d) >= 7 {
		mon = strings.TrimPrefix(d[5:7], "0")
	}
	if len(d) >= 10 {
		md = fmt.Sprintf("%s/%s", strings.TrimPrefix(d[5:7], "0"), strings.TrimPrefix(d[8:10], "0"))
	}
	return fmt.Sprintf("%s월에 이미 있습니다(%s · %s)", mon, md, st)
}

func ErrMonthDuplicate(v *model.MaintenanceVisit) error {
	return MonthDupError{Existing: v}
}

// SetVisitDate 일일 업무 등록에서 점검 카드를 다른 날짜로 옮겼을 때 방문일을 맞춘다.
// 완료된 방문은 실적이므로 그대로 두고, 같은 날 같은 대상이 이미 있으면 조용히 넘긴다.
func (r *MaintenanceRepo) SetVisitDate(visitID, visitDate string) error {
	visitID = strings.TrimSpace(visitID)
	parsed, err := model.ParseAppDate(visitDate)
	if err != nil {
		return err
	}
	visitDate = parsed
	if visitID == "" || visitDate == "" {
		return nil
	}
	var oldPlan, oldDate string
	var done int
	if e := r.db.QueryRow(`SELECT plan_id, visit_date, COALESCE(completed,0) FROM maintenance_visits WHERE visit_id=?`, visitID).Scan(&oldPlan, &oldDate, &done); e != nil || done != 0 || oldDate == visitDate {
		return nil
	}
	target, err := r.PlanIDForVisitDate(oldPlan, visitDate) // 95-285
	if err != nil {
		return err
	}
	_, err = r.db.Exec(`
		UPDATE maintenance_visits SET visit_date=?, plan_id=?
		WHERE visit_id=? AND visit_date!=? AND COALESCE(completed,0)=0`,
		visitDate, target, visitID, visitDate)
	if err != nil && strings.Contains(strings.ToUpper(err.Error()), "UNIQUE") {
		return nil
	}
	if err == nil {
		r.invalidateOpenUnassignedSlotsCache()
	}
	return err
}

// SetVisitCompleted 방문 완료 표시를 켜고 끈다. 끄면 실제 방문일도 지운다.
func (r *MaintenanceRepo) SetVisitCompleted(visitID string, done bool, doneDate string) error {
	var label string
	_ = r.db.QueryRow(`SELECT COALESCE(visit_date,'') FROM maintenance_visits WHERE visit_id=?`, visitID).Scan(&label)
	if label == "" {
		label = visitID
	}
	err := touchUpdate(r.db, "maintenance_visits", "visit_id", visitID, label, func() error {
		if !done {
			_, err := r.db.Exec(
				`UPDATE maintenance_visits SET completed=0, completed_date=NULL WHERE visit_id=?`, visitID)
			return err
		}
		if doneDate == "" {
			_, err := r.db.Exec(
				`UPDATE maintenance_visits SET completed=1, completed_date=visit_date WHERE visit_id=?`, visitID)
			return err
		}
		_, err := r.db.Exec(
			`UPDATE maintenance_visits SET completed=1, completed_date=? WHERE visit_id=?`, doneDate, visitID)
		return err
	})
	if err == nil {
		if done {
			_, _ = r.EnsureVisitProject(visitID) // 95-218 ②: 완료로 바꿀 때 후보가 1개면 사업을 채운다
		}
		r.invalidateOpenUnassignedSlotsCache()
	}
	return err
}

// CompleteVisitsUntil 지정일까지의 방문을 한 번에 완료 처리한다(과거 일정 일괄 정리용).
// onlyAssignees가 있으면 해당 담당자명만 처리한다(기술담당 내 일정 범위).
func (r *MaintenanceRepo) CompleteVisitsUntil(planID, until string, onlyAssignees []string) (int, error) {
	where := `plan_id=? AND visit_date <= ? AND COALESCE(completed,0)=0`
	args := []interface{}{planID, until}
	names := cleanAssignees(onlyAssignees)
	if len(names) > 0 {
		parts := make([]string, len(names))
		for i, n := range names {
			parts[i] = "LOWER(TRIM(COALESCE(assignee,''))) = LOWER(?)"
			args = append(args, n)
		}
		where += " AND (" + strings.Join(parts, " OR ") + ")"
	}
	rows, err := r.db.Query(`SELECT visit_id, COALESCE(visit_date,'') FROM maintenance_visits WHERE `+where, args...)
	if err != nil {
		return 0, err
	}
	type hit struct{ id, date, before string }
	var hits []hit
	for rows.Next() {
		var id, date string
		if err := rows.Scan(&id, &date); err != nil {
			rows.Close()
			return 0, err
		}
		hits = append(hits, hit{id: id, date: date})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(hits) == 0 {
		return 0, nil
	}
	for i := range hits {
		hits[i].before = rowJSON(r.db, "maintenance_visits", "visit_id", hits[i].id)
	}
	res, err := r.db.Exec(`
		UPDATE maintenance_visits
		SET completed=1, completed_date=COALESCE(NULLIF(completed_date,''), visit_date)
		WHERE `+where, args...)
	if err != nil {
		return 0, err
	}
	for _, h := range hits {
		_, _ = r.EnsureVisitProject(h.id) // 95-218 ②: 일괄 완료도 후보가 1개면 사업을 채운다
		logUpdate(r.db, "maintenance_visits", "visit_id", h.id, h.date, h.before)
	}
	n, _ := res.RowsAffected()
	r.invalidateOpenUnassignedSlotsCache()
	return int(n), nil
}

func nullIfEmpty(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

func (r *MaintenanceRepo) DeleteVisit(visitID string) error {
	v, err := r.GetVisit(visitID)
	if err != nil {
		return err
	}
	if v == nil {
		return fmt.Errorf("방문을 찾을 수 없습니다")
	}
	if v.Completed {
		return fmt.Errorf("완료된 방문은 삭제할 수 없습니다")
	}
	if model.VisitDeleteProtected(v.VisitDate, r.nowTime()) {
		return ErrVisitDeleteProtected
	}
	return r.removeVisitRow(visitID)
}

func (r *MaintenanceRepo) removeVisitRow(visitID string) error {
	err := touchDelete(r.db, "maintenance_visits", "visit_id", visitID, "정기점검", func() error {
		_, _ = r.db.Exec(`DELETE FROM maintenance_visit_assignees WHERE visit_id=?`, visitID)
		_, _ = r.db.Exec(`DELETE FROM maintenance_visit_targets WHERE visit_id=?`, visitID)
		_, err := r.db.Exec(`DELETE FROM maintenance_visits WHERE visit_id = ?`, visitID)
		return err
	})
	if err != nil {
		return err
	}
	_, _ = r.db.Exec(`DELETE FROM work_tasks WHERE source_type='maintenance' AND source_id=?`, visitID)
	r.invalidateOpenUnassignedSlotsCache()
	return nil
}

func (r *MaintenanceRepo) ListSiteConfigs() ([]model.MaintenanceSiteConfig, error) {
	rows, err := r.db.Query(`
		SELECT s.customer_id, s.short_name, COALESCE(s.region,''),
		       s.has_klas, s.has_rfid, COALESCE(s.inspection_cycle,'monthly'),
		       s.entry_category, COALESCE(s.fixed_rule,''),
		       COALESCE(c.org_name,''),
		       COALESCE(c.addr_sido,''), COALESCE(c.addr_sigungu,''),
		       COALESCE(NULLIF(TRIM(s.org_id),''), c.org_id, ''), COALESCE(s.rounds_per_period,1),
		       COALESCE(s.bulk_batch_id,''), COALESCE(s.updated_at,'')
		FROM maintenance_site_config s
		LEFT JOIN customers c ON c.customer_id = s.customer_id
		ORDER BY s.region, s.short_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.MaintenanceSiteConfig
	for rows.Next() {
		var cfg model.MaintenanceSiteConfig
		var klas, rfid int
		if err := rows.Scan(&cfg.CustomerID, &cfg.ShortName, &cfg.Region, &klas, &rfid, &cfg.InspectionCycle, &cfg.EntryCategory, &cfg.FixedRule, &cfg.OrgName, &cfg.AddrSido, &cfg.AddrSigungu, &cfg.OrgID, &cfg.RoundsPerPeriod, &cfg.BulkBatchID, &cfg.UpdatedAt); err != nil {
			return nil, err
		}
		cfg.HasKlas = klas == 1
		cfg.HasRfid = rfid == 1
		out = append(out, cfg)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := r.hydrateSiteConfigs(out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *MaintenanceRepo) GetSiteConfig(customerID string) (*model.MaintenanceSiteConfig, error) {
	var c model.MaintenanceSiteConfig
	var klas, rfid int
	err := r.db.QueryRow(`
		SELECT s.customer_id, s.short_name, COALESCE(s.region,''),
		       s.has_klas, s.has_rfid, COALESCE(s.inspection_cycle,'monthly'),
		       s.entry_category, COALESCE(s.fixed_rule,''),
		       COALESCE(NULLIF(TRIM(s.org_id),''), c.org_id, ''),
		       COALESCE(s.rounds_per_period,1), COALESCE(s.bulk_batch_id,''), COALESCE(s.updated_at,'')
		FROM maintenance_site_config s
		LEFT JOIN customers c ON c.customer_id = s.customer_id
		WHERE s.customer_id = ?`, customerID).
		Scan(&c.CustomerID, &c.ShortName, &c.Region, &klas, &rfid, &c.InspectionCycle, &c.EntryCategory, &c.FixedRule, &c.OrgID, &c.RoundsPerPeriod, &c.BulkBatchID, &c.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.HasKlas = klas == 1
	c.HasRfid = rfid == 1
	list := []model.MaintenanceSiteConfig{c}
	if err := r.hydrateSiteConfigs(list); err != nil {
		return nil, err
	}
	return &list[0], nil
}

func (r *MaintenanceRepo) UpsertSiteConfig(c *model.MaintenanceSiteConfig) error {
	klas, rfid := 0, 0
	if c.HasKlas {
		klas = 1
	}
	if c.HasRfid {
		rfid = 1
	}
	if c.InspectionCycle == "" {
		c.InspectionCycle = "monthly"
	}
	res, err := r.db.Exec(`
		UPDATE maintenance_site_config SET
			short_name = ?, region = ?, has_klas = ?, has_rfid = ?,
			inspection_cycle = ?, entry_category = ?, fixed_rule = ?,
			rounds_per_period = ?, updated_at = CURRENT_TIMESTAMP
		WHERE customer_id = ?`,
		c.ShortName, c.Region, klas, rfid, c.InspectionCycle, c.EntryCategory, nullString(c.FixedRule), c.SiteRounds(), c.CustomerID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		r.invalidateOpenUnassignedSlotsCache()
		return nil
	}
	_, err = r.db.Exec(`
		INSERT INTO maintenance_site_config
		(customer_id, short_name, region, has_klas, has_rfid, inspection_cycle, entry_category, fixed_rule, rounds_per_period, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?, CURRENT_TIMESTAMP)`,
		c.CustomerID, c.ShortName, c.Region, klas, rfid, c.InspectionCycle, c.EntryCategory, nullString(c.FixedRule), c.SiteRounds())
	if err == nil {
		r.invalidateOpenUnassignedSlotsCache()
	}
	return err
}

func nullString(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

func (r *MaintenanceRepo) DeleteSiteConfig(customerID string) error {
	_, _ = r.db.Exec(`DELETE FROM site_inspection_products WHERE customer_id = ?`, customerID)
	_, err := r.db.Exec(`DELETE FROM maintenance_site_config WHERE customer_id = ?`, customerID)
	if err == nil {
		r.invalidateOpenUnassignedSlotsCache()
	}
	return err
}

// SiteCustomerHit 점검 사이트 고객 검색 한 건. 95-6·95-22
type SiteCustomerHit struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Region     string `json:"region"`
	Registered bool   `json:"registered,omitempty"`
	EditHref   string `json:"edit_href,omitempty"`
}

func (r *MaintenanceRepo) siteConfigIDSet() (map[string]bool, error) {
	rows, err := r.db.Query(`SELECT customer_id FROM maintenance_site_config`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (r *MaintenanceRepo) annotateSiteHits(opts []CustomerOption) []SiteCustomerHit {
	ids, err := r.siteConfigIDSet()
	if err != nil {
		ids = map[string]bool{}
	}
	out := make([]SiteCustomerHit, 0, len(opts))
	for _, o := range opts {
		hit := SiteCustomerHit{ID: o.ID, Name: o.Name, Region: o.Region}
		if ids[o.ID] {
			hit.Registered = true
			hit.EditHref = "/maintenance/sites/" + urlPathEscape(o.ID) + "/edit"
		}
		out = append(out, hit)
	}
	return out
}

func urlPathEscape(s string) string {
	return strings.ReplaceAll(s, " ", "%20")
}

func likeContains(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

// SearchCustomersWithoutConfig Lookup 후 등록 여부를 붙인다. 이미 등록된 고객도 반환한다(95-22).
func (r *MaintenanceRepo) SearchCustomersWithoutConfig(orgID, q string, limit int) ([]SiteCustomerHit, error) {
	if r == nil || r.db == nil {
		return nil, nil
	}
	_ = orgID
	q = strings.TrimSpace(q)
	if utf8.RuneCountInString(q) < 2 {
		return nil, nil
	}
	if limit <= 0 || limit > 20 {
		limit = 20
	}
	opts, _, err := NewCustomerRepo(r.db).Lookup(CustomerQuery{Scope: ScopeSite, Q: q, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := r.annotateSiteHits(opts)
	if out == nil {
		out = []SiteCustomerHit{}
	}
	return out, nil
}

// periodicCycleRank 점검 간격이 짧은 순. 한 기관에 주기가 섞여 있으면 가장 짧은 주기를 따른다.
var periodicCycleRank = map[string]int{
	"monthly":        1,
	"odd_bimonthly":  2,
	"even_bimonthly": 2,
	"quarterly":      3,
	"semi":           4,
	"yearly":         5,
}

// SiteConfigSyncResult 자산 기준 일괄 생성 결과
type SiteConfigSyncResult struct {
	Added   int      // 새로 만든 사이트 설정 수
	Skipped int      // 이미 설정이 있어 건너뛴 기관 수
	Names   []string // 새로 만든 기관명
}

// SyncSiteConfigsFromAssets 유상 유지보수 계약 + 정기 점검주기를 가진 자산의 기관에
// 점검 사이트 설정을 만든다. 이미 설정이 있는 기관은 손대지 않는다.
func (r *MaintenanceRepo) SyncSiteConfigsFromAssets() (SiteConfigSyncResult, error) {
	var res SiteConfigSyncResult
	targets, skipped, err := r.siteConfigCandidates()
	if err != nil {
		return res, err
	}
	res.Skipped = skipped

	for _, cfg := range targets {
		c := cfg
		if err := r.UpsertSiteConfig(&c); err != nil {
			return res, fmt.Errorf("%s 설정 생성: %w", c.ShortName, err)
		}
		res.Added++
		res.Names = append(res.Names, c.ShortName)
	}
	return res, nil
}

// PreviewSiteConfigsFromAssets 저장하지 않고 추가 대상만 계산
func (r *MaintenanceRepo) PreviewSiteConfigsFromAssets() ([]model.MaintenanceSiteConfig, error) {
	targets, _, err := r.siteConfigCandidates()
	return targets, err
}

func (r *MaintenanceRepo) siteConfigCandidates() ([]model.MaintenanceSiteConfig, int, error) {
	skipped := 0
	rows, err := r.db.Query(`
		SELECT a.customer_id,
		       COALESCE(NULLIF(TRIM(c.org_name),''), NULLIF(TRIM(c.official_name),''), a.customer_id),
		       COALESCE(c.addr_sido,''),
		       GROUP_CONCAT(DISTINCT TRIM(LOWER(a.maint_cycle))),
		       MAX(CASE WHEN LOWER(COALESCE(a.product_category,'')) = 'rfid' THEN 1 ELSE 0 END),
		       MAX(CASE WHEN UPPER(COALESCE(a.product_name,'')) LIKE '%KLAS%'
		                  OR UPPER(COALESCE(a.model_name,'')) LIKE '%KLAS%' THEN 1 ELSE 0 END),
		       MAX(CASE WHEN EXISTS (SELECT 1 FROM maintenance_site_config s
		                             WHERE s.customer_id = a.customer_id) THEN 1 ELSE 0 END)
		FROM assets a
		JOIN customers c ON c.customer_id = a.customer_id
		WHERE TRIM(LOWER(COALESCE(a.maint_contract_type,''))) = 'paid'
		  AND COALESCE(a.is_managed,1)=1
		  AND LOWER(TRIM(COALESCE(a.management_type,''))) != 'third_party'
		  AND TRIM(LOWER(COALESCE(a.maint_cycle,''))) IN
		      ('monthly','odd_bimonthly','even_bimonthly','quarterly','semi','yearly')
		GROUP BY a.customer_id
		ORDER BY 2`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var targets []model.MaintenanceSiteConfig
	for rows.Next() {
		var customerID, orgName, sido, cycles string
		var hasRfid, hasKlas, exists int
		if err := rows.Scan(&customerID, &orgName, &sido, &cycles, &hasRfid, &hasKlas, &exists); err != nil {
			return nil, 0, err
		}
		if exists == 1 {
			skipped++
			continue
		}
		targets = append(targets, model.MaintenanceSiteConfig{
			CustomerID:      customerID,
			ShortName:       strings.TrimSpace(orgName),
			Region:          shortRegionName(sido),
			HasKlas:         hasKlas == 1,
			HasRfid:         hasRfid == 1,
			InspectionCycle: shortestCycle(cycles),
			EntryCategory:   "normal",
			OrgName:         strings.TrimSpace(orgName),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return targets, skipped, nil
}

// shortestCycle GROUP_CONCAT 으로 모인 주기 중 간격이 가장 짧은 값
func shortestCycle(concat string) string {
	best, bestRank := "monthly", 99
	for _, v := range strings.Split(concat, ",") {
		v = strings.TrimSpace(v)
		rank, ok := periodicCycleRank[v]
		if ok && rank < bestRank {
			best, bestRank = v, rank
		}
	}
	return best
}

// shortRegionName 행정구역 정식명칭을 점검표에 쓰는 축약형으로 (충청남도 → 충남)
func shortRegionName(sido string) string {
	return model.ShortRegionName(sido)
}

// TouchPlanUpdated 계획 수정 시각
func (r *MaintenanceRepo) TouchPlanUpdated(planID string) {
	_, _ = r.db.Exec(`UPDATE maintenance_plans SET updated_at = CURRENT_TIMESTAMP WHERE plan_id = ?`, planID)
}
