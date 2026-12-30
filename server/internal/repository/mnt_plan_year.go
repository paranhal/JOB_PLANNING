package repository

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"customer-support/internal/model"
)

// 95-285: 방문의 계획 연도 = 방문 날짜 연도. 계획은 방문이 속한 조직 안에서만 찾고, 자동으로 만들지 않는다.

// PlanMissingError 방문 날짜 연도의 계획이 그 조직에 없다.
type PlanMissingError struct {
	Year  int
	OrgID string
}

func (e PlanMissingError) Error() string {
	return fmt.Sprintf("%d년 정기점검 계획이 없습니다. 먼저 %d년 계획을 만든 뒤 저장하세요", e.Year, e.Year)
}

// ErrCompletedYearMove 완료 방문은 다른 연도 계획으로 옮기지 않는다.
var ErrCompletedYearMove = fmt.Errorf("완료된 방문은 옮길 수 없습니다. 다음 해 방문은 방문 추가에서 새로 등록하세요")

// VisitDateYear 날짜 문자열의 연도. 날짜가 비었거나 형식이 아니면 0.
func VisitDateYear(date string) int {
	date = strings.TrimSpace(date)
	if len(date) < 10 || date[4] != '-' {
		return 0
	}
	y, err := strconv.Atoi(date[:4])
	if err != nil {
		return 0
	}
	return y
}

type rowQueryer interface {
	QueryRow(query string, args ...any) *sql.Row
}

// planIDForVisitDate 현재 계획과 날짜로 저장할 계획 ID를 정한다. 트랜잭션에서도 쓴다.
func planIDForVisitDate(q rowQueryer, planID, date string) (string, error) {
	year := VisitDateYear(date)
	if year == 0 {
		return planID, nil
	}
	var planYear int
	var org string
	err := q.QueryRow(`SELECT COALESCE(plan_year,0), COALESCE(org_id,'') FROM maintenance_plans WHERE plan_id=?`, planID).Scan(&planYear, &org)
	if err == sql.ErrNoRows {
		return planID, nil
	}
	if err != nil {
		return "", err
	}
	if planYear <= 0 || planYear == year {
		return planID, nil
	}
	var target string
	err = q.QueryRow(`SELECT plan_id FROM maintenance_plans WHERE plan_year=? AND COALESCE(org_id,'')=?`, year, org).Scan(&target)
	if err == sql.ErrNoRows {
		return "", PlanMissingError{Year: year, OrgID: org}
	}
	if err != nil {
		return "", err
	}
	return target, nil
}

// PlanIDForVisitDate 저장 경로가 함께 쓰는 해석기.
func (r *MaintenanceRepo) PlanIDForVisitDate(planID, date string) (string, error) {
	return planIDForVisitDate(r.db, planID, date)
}

// ErrPlanYearMismatch 계획 연도와 방문 날짜 연도가 다른 직접 저장.
var ErrPlanYearMismatch = fmt.Errorf("계획 연도와 방문 날짜의 연도가 다릅니다")

// checkPlanYear 저장 직전 방어. 해석(PlanIDForVisitDate)을 거치지 않은 경로를 막는다.
func (r *MaintenanceRepo) checkPlanYear(planID, date string) error {
	target, err := r.PlanIDForVisitDate(planID, date)
	if err != nil {
		return err
	}
	if target != planID {
		return ErrPlanYearMismatch
	}
	return nil
}

// ResolvePlanForDate 조직의 해당 날짜 연도 계획. 없으면 PlanMissingError.
func (r *MaintenanceRepo) ResolvePlanForDate(orgID, date string) (*model.MaintenancePlan, error) {
	year := VisitDateYear(date)
	if year == 0 {
		return nil, fmt.Errorf("날짜 형식이 아닙니다")
	}
	var id string
	err := r.db.QueryRow(`SELECT plan_id FROM maintenance_plans WHERE plan_year=? AND COALESCE(org_id,'')=?`, year, strings.TrimSpace(orgID)).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, PlanMissingError{Year: year, OrgID: orgID}
	}
	if err != nil {
		return nil, err
	}
	return r.GetPlan(id)
}

// YearMismatchVisit 계획 연도와 방문 날짜 연도가 다른 건.
type YearMismatchVisit struct {
	VisitID, PlanID, VisitDate, OrgName, Assignee string
	PlanYear, DateYear                            int
	Completed, HasTargetPlan                      bool
}

// ListYearMismatchVisits 조직의 연도 불일치 방문. 읽기 전용.
func (r *MaintenanceRepo) ListYearMismatchVisits(orgID string) ([]YearMismatchVisit, error) {
	rows, err := r.db.Query(`
		SELECT v.visit_id, v.plan_id, v.visit_date, COALESCE(c.org_name,v.customer_id), COALESCE(v.assignee,''),
		       p.plan_year, COALESCE(v.completed,0),
		       EXISTS(SELECT 1 FROM maintenance_plans t WHERE t.plan_year=CAST(substr(v.visit_date,1,4) AS INTEGER) AND COALESCE(t.org_id,'')=COALESCE(p.org_id,''))
		FROM maintenance_visits v
		JOIN maintenance_plans p ON p.plan_id=v.plan_id
		LEFT JOIN customers c ON c.customer_id=v.customer_id
		WHERE COALESCE(p.org_id,'')=? AND length(v.visit_date)>=10 AND CAST(substr(v.visit_date,1,4) AS INTEGER)<>p.plan_year
		ORDER BY v.visit_date, v.visit_id`, strings.TrimSpace(orgID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []YearMismatchVisit
	for rows.Next() {
		var x YearMismatchVisit
		if err := rows.Scan(&x.VisitID, &x.PlanID, &x.VisitDate, &x.OrgName, &x.Assignee, &x.PlanYear, &x.Completed, &x.HasTargetPlan); err != nil {
			return nil, err
		}
		x.DateYear = VisitDateYear(x.VisitDate)
		out = append(out, x)
	}
	return out, rows.Err()
}

// RealignVisitPlan 날짜는 두고 계획만 날짜 연도에 맞춘다. 사람이 목록에서 고른 건에만 쓴다.
func (r *MaintenanceRepo) RealignVisitPlan(visitID string) error {
	var planID, date string
	var completed int
	if err := r.db.QueryRow(`SELECT plan_id, visit_date, COALESCE(completed,0) FROM maintenance_visits WHERE visit_id=?`, visitID).Scan(&planID, &date, &completed); err != nil {
		return fmt.Errorf("방문을 찾을 수 없습니다")
	}
	if completed != 0 {
		return ErrCompletedYearMove
	}
	target, err := r.PlanIDForVisitDate(planID, date)
	if err != nil || target == planID {
		return err
	}
	if err := touchUpdate(r.db, "maintenance_visits", "visit_id", visitID, date, func() error {
		_, err := r.db.Exec(`UPDATE maintenance_visits SET plan_id=? WHERE visit_id=?`, target, visitID)
		return err
	}); err != nil {
		if strings.Contains(strings.ToUpper(err.Error()), "UNIQUE") {
			return fmt.Errorf("옮길 계획에 같은 날짜·같은 고객의 방문이 이미 있습니다")
		}
		return err
	}
	r.TouchPlanUpdated(planID)
	r.TouchPlanUpdated(target)
	r.invalidateOpenUnassignedSlotsCache()
	return nil
}
