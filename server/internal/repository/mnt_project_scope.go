package repository

import (
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"time"

	"customer-support/internal/model"
)

// 95-294: 그 연도에 사업 점검 사이트를 등록한 조직은 등록된 (사업, 고객, 점검대상)만 대상으로 한다.
// 자동 배정·대기 목록·기간 의무·월 점검 대상이 모두 이 함수 하나로 판정한다.
// 등록이 하나도 없으면 받은 목록을 그대로 돌려준다(기존 동작).

type mntProjectItem struct {
	ProjectID, ProjectName, CustomerID, Product string
}

type mntItemSnapshot struct {
	at    time.Time
	byKey map[string][]mntProjectItem // 조직|연도
}

var mntItemSnapshots sync.Map // *sql.DB → *mntItemSnapshot

// mntItemSnap 등록 전체를 쿼리 한 번으로 읽어 1초 동안 재사용한다(점검 화면 쿼리 상한).
// 가져오기는 저장 직후 비우고, 그 밖의 사이트 변경은 1초 안에 반영된다.
func (r *MaintenanceRepo) mntItemSnap() *mntItemSnapshot {
	if v, ok := mntItemSnapshots.Load(r.db); ok {
		if sn := v.(*mntItemSnapshot); time.Since(sn.at) < time.Second {
			return sn
		}
	}
	sn := &mntItemSnapshot{at: time.Now(), byKey: map[string][]mntProjectItem{}}
	rows, err := r.db.Query(`
		SELECT ps.org_id, w.plan_year, ps.project_id, COALESCE(w.name,''), ps.customer_id, i.product_type
		  FROM project_site_mnt_items i
		  JOIN project_sites ps ON ps.id = i.project_site_id
		  JOIN work_projects w ON w.project_id = ps.project_id
		 WHERE i.is_active=1 AND ps.is_active=1 AND ps.status!='excluded' AND COALESCE(ps.customer_id,'')!=''
		 ORDER BY w.name, ps.project_id, ps.customer_id, i.product_type`)
	if err != nil {
		return sn
	}
	defer rows.Close()
	for rows.Next() {
		var org string
		var year int
		var it mntProjectItem
		if rows.Scan(&org, &year, &it.ProjectID, &it.ProjectName, &it.CustomerID, &it.Product) == nil {
			key := fmt.Sprintf("%s|%d", org, year)
			sn.byKey[key] = append(sn.byKey[key], it)
		}
	}
	if rows.Err() == nil {
		mntItemSnapshots.Store(r.db, sn)
	}
	return sn
}

// ScopeSiteConfigs 사업 등록이 있으면 (고객, 사업)마다 한 항목으로 바꾸고 점검대상을 등록분으로 좁힌다.
func (r *MaintenanceRepo) ScopeSiteConfigs(orgID string, year int, cfgs []model.MaintenanceSiteConfig) []model.MaintenanceSiteConfig {
	for _, c := range cfgs {
		if c.ProjectID != "" {
			return cfgs // 이미 좁힌 목록
		}
	}
	if r == nil || r.db == nil {
		return cfgs
	}
	items := r.mntItemSnap().byKey[fmt.Sprintf("%s|%d", strings.TrimSpace(orgID), year)]
	if len(items) == 0 {
		return cfgs
	}
	byCust := map[string]model.MaintenanceSiteConfig{}
	for _, c := range cfgs {
		byCust[c.CustomerID] = c
	}
	out := []model.MaintenanceSiteConfig{}
	at := map[string]int{}
	for _, it := range items {
		base, ok := byCust[it.CustomerID]
		if !ok {
			continue
		}
		key := model.UnitKey(it.CustomerID, it.ProjectID)
		i, seen := at[key]
		if !seen {
			c := base
			c.ProjectID, c.ProjectName = it.ProjectID, it.ProjectName
			c.Products = []model.InspectionProduct{}
			c.HasKlas, c.HasRfid = false, false
			out = append(out, c)
			i = len(out) - 1
			at[key] = i
		}
		if it.Product == "" {
			continue
		}
		code := model.VisitProductSlotKeyFor(it.Product, base.Products)
		if code == "generic" {
			code = it.Product
		}
		out[i].Products = append(out[i].Products, model.InspectionProduct{Code: code, Name: it.Product, IsActive: true})
		switch code {
		case "klas":
			out[i].HasKlas = true
		case "rfid":
			out[i].HasRfid = true
		}
	}
	return out
}

// ScopeForPlan 계획의 조직·연도로 좁힌다.
func (r *MaintenanceRepo) ScopeForPlan(planID string, cfgs []model.MaintenanceSiteConfig) []model.MaintenanceSiteConfig {
	if r == nil || r.db == nil || len(r.mntItemSnap().byKey) == 0 {
		return cfgs
	}
	var org string
	var year int
	err := r.db.QueryRow(`SELECT COALESCE(org_id,''), plan_year FROM maintenance_plans WHERE plan_id=?`, planID).Scan(&org, &year)
	if err != nil && err != sql.ErrNoRows {
		return cfgs
	}
	return r.ScopeSiteConfigs(org, year, cfgs)
}

// VisitHasActionRecord 비고·시간·장비·사인·결과서·연결 업무의 조치 흔적이 있는지(95-294 삭제 보호).
func (r *MaintenanceRepo) VisitHasActionRecord(v model.MaintenanceVisit) bool {
	if r.visitHasActionRecord(v) {
		return true
	}
	var n int
	_ = r.db.QueryRow(`SELECT COUNT(*) FROM work_tasks
		WHERE source_type='maintenance' AND source_id=?
		  AND (COALESCE(action_taken,'')!='' OR COALESCE(action_start_at,'')!=''
		       OR status IN ('in_progress','done','completed'))`, v.VisitID).Scan(&n)
	return n > 0
}

// RemoveVisit 보호 정책을 이미 확인한 방문을 지운다(mntdelete 전용). 완료 건은 여기서도 막는다.
func (r *MaintenanceRepo) RemoveVisit(visitID string) error {
	v, err := r.GetVisit(visitID)
	if err != nil || v == nil {
		return fmt.Errorf("방문을 찾을 수 없습니다")
	}
	if v.Completed || r.VisitHasActionRecord(*v) {
		return fmt.Errorf("완료·조치 기록이 있는 방문은 삭제할 수 없습니다")
	}
	return r.removeVisitRow(visitID)
}

// Clock 저장소 시계(테스트에서 고정).
func (r *MaintenanceRepo) Clock() time.Time { return r.nowTime() }

// BatchUnits 가져오기 배치로 등록한 점검 단위("고객@사업").
func (r *MaintenanceRepo) BatchUnits(batchID string) map[string]bool {
	out := map[string]bool{}
	rows, err := r.db.Query(`SELECT ps.customer_id, ps.project_id FROM project_site_mnt_items i
		JOIN project_sites ps ON ps.id=i.project_site_id WHERE i.batch_id=?`, batchID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c, p string
		if rows.Scan(&c, &p) == nil {
			out[model.UnitKey(c, p)] = true
		}
	}
	return out
}

// MntImportBatch 가져오기 기록.
type MntImportBatch struct {
	ID, DestProjectID, DestName, Source, FileName, At string
	Added                                             int
}

func (r *MaintenanceRepo) ListImportBatches(orgID string) []MntImportBatch {
	own, ownArgs := mustOrgSQL("b", orgID)
	rows, err := r.db.Query(`SELECT b.id, b.dest_project_id, COALESCE(w.name,''), b.source, b.file_name, b.at, b.added
		FROM mnt_import_batches b LEFT JOIN work_projects w ON w.project_id=b.dest_project_id
		WHERE 1=1`+own+` ORDER BY b.at DESC, b.id DESC LIMIT 50`, ownArgs...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []MntImportBatch
	for rows.Next() {
		var b MntImportBatch
		if rows.Scan(&b.ID, &b.DestProjectID, &b.DestName, &b.Source, &b.FileName, &b.At, &b.Added) == nil {
			out = append(out, b)
		}
	}
	return out
}

// ProjectName 화면 표시용 사업명.
func (r *MaintenanceRepo) ProjectName(projectID string) string {
	return workProjectName(r.db, projectID)
}
