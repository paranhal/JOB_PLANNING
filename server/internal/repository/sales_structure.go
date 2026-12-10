package repository

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"customer-support/internal/model"

	"github.com/google/uuid"
)

// 95-264: 영업 수행 구조(sales_phases / sales_packages / sales_plans / sales_plan_sites) 저장소.
// 진행 판정은 model/sales_structure.go 의 순수 함수가 한다. 여기서는 읽어 와 넣어 주기만 한다.

var errSSNotFound = fmt.Errorf("수행 구조 항목을 찾을 수 없습니다")

func ssTableMissing(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no such table")
}

// LoadSalesStructure 영업 건의 단계·하부 업무와 판정 결과. 구조가 없으면 nil.
func (r *SalesRepo) LoadSalesStructure(salesID, today string) ([]model.SalesPhase, error) {
	salesID = strings.TrimSpace(salesID)
	if salesID == "" {
		return nil, nil
	}
	rows, err := r.db.Query(`SELECT phase_id, name, sort_order, weight, plan_start, plan_end, status, note, created_by
		FROM sales_phases WHERE sales_id=? ORDER BY sort_order, created_at, phase_id`, salesID)
	if err != nil {
		if ssTableMissing(err) {
			return nil, nil
		}
		return nil, err
	}
	var phases []model.SalesPhase
	idx := map[string]int{}
	for rows.Next() {
		p := model.SalesPhase{SalesID: salesID}
		if err := rows.Scan(&p.PhaseID, &p.Name, &p.SortOrder, &p.Weight, &p.PlanStart, &p.PlanEnd, &p.Status, &p.Note, &p.CreatedBy); err != nil {
			rows.Close()
			return nil, err
		}
		idx[p.PhaseID] = len(phases)
		phases = append(phases, p)
	}
	rows.Close()
	if len(phases) == 0 {
		return nil, nil
	}
	acts, err := r.packageActivityCounts(salesID, today)
	if err != nil {
		return nil, err
	}
	pr, err := r.db.Query(`SELECT package_id, phase_id, name, sort_order, weight, track_mode, due_date, assignee_uid, status, done_date, next_note
		FROM sales_packages WHERE sales_id=? ORDER BY sort_order, created_at, package_id`, salesID)
	if err != nil {
		return nil, err
	}
	for pr.Next() {
		k := model.SalesPackage{SalesID: salesID}
		if err := pr.Scan(&k.PackageID, &k.PhaseID, &k.Name, &k.SortOrder, &k.Weight, &k.TrackMode, &k.DueDate, &k.AssigneeUID, &k.Status, &k.DoneDate, &k.NextNote); err != nil {
			pr.Close()
			return nil, err
		}
		if c, ok := acts[k.PackageID]; ok {
			k.ActCount, k.ActTotal = c[0], c[1]
		}
		if i, ok := idx[k.PhaseID]; ok {
			phases[i].Packages = append(phases[i].Packages, k)
		}
	}
	pr.Close()
	if err := r.fillSiteCounts(salesID, today, phases); err != nil {
		return nil, err
	}
	for i := range phases {
		for j := range phases[i].Packages {
			k := &phases[i].Packages[j]
			k.View = model.PackageState(model.SalesPackageInput{
				Status: k.Status, TrackMode: k.TrackMode, DueDate: k.DueDate,
				ActCount: k.ActCount, SitesTotal: k.SitesTotal, SitesDone: k.SitesDone, LatePlans: k.LatePlans,
			}, today)
		}
		phases[i].View = model.PhaseProgress(phases[i].Status, phases[i].PlanEnd, today, phases[i].Packages)
	}
	return phases, nil
}

// packageActivityCounts package_id → [실적 활동 수, 전체 활동 수]. 예정(미래) 활동은 실적이 아니다.
func (r *SalesRepo) packageActivityCounts(salesID, today string) (map[string][2]int, error) {
	out := map[string][2]int{}
	rows, err := r.db.Query(`SELECT package_id, activity_id, activity_date FROM sales_activities
		WHERE sales_id=? AND COALESCE(package_id,'')<>''`, salesID)
	if err != nil {
		if strings.Contains(err.Error(), "no such column") || ssTableMissing(err) {
			return out, nil
		}
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pid, aid, date string
		if err := rows.Scan(&pid, &aid, &date); err != nil {
			return nil, err
		}
		c := out[pid]
		c[1]++
		if model.SalesActivityPerformed(model.SalesActivity{ActivityID: aid, SalesID: salesID, ActivityDate: date}, today) {
			c[0]++
		}
		out[pid] = c
	}
	return out, rows.Err()
}

// fillSiteCounts site 모드 하부 업무의 작업 계획·대상 사이트·방문 집계를 채운다(95-264 3단계).
// 방문 = 이 영업 건의 활동 중 방법이 방문이고 사이트가 맞으며 실적인 것(날짜가 오늘 이전). 활동의 package_id 와 무관하다.
// 제외된 사이트는 분모에서 뺀다. 같은 사이트가 여러 계획·하부 업무에 있어도 각각 독립으로 센다.
func (r *SalesRepo) fillSiteCounts(salesID, today string, phases []model.SalesPhase) error {
	siteMode := map[string]bool{}
	for _, ph := range phases {
		for _, k := range ph.Packages {
			if k.TrackMode == model.SSModeSite {
				siteMode[k.PackageID] = true
			}
		}
	}
	if len(siteMode) == 0 {
		return nil
	}
	plansBy := map[string][]model.SalesPlan{}
	planIdx := map[string]*model.SalesPlan{}
	rows, err := r.db.Query(`SELECT plan_id, package_id, name, due_date, sort_order FROM sales_plans WHERE sales_id=? ORDER BY sort_order, created_at, plan_id`, salesID)
	if err != nil {
		return err
	}
	var all []model.SalesPlan
	for rows.Next() {
		var p model.SalesPlan
		if err := rows.Scan(&p.PlanID, &p.PackageID, &p.Name, &p.DueDate, &p.SortOrder); err != nil {
			rows.Close()
			return err
		}
		p.SalesID = salesID
		all = append(all, p)
	}
	rows.Close()
	if len(all) == 0 {
		return nil
	}
	excluded := map[string]bool{}
	er, err := r.db.Query(`SELECT customer_id, excluded FROM sales_project_sites WHERE sales_id=?`, salesID)
	if err != nil {
		return err
	}
	registered := map[string]bool{}
	for er.Next() {
		var id string
		var ex int
		if er.Scan(&id, &ex) == nil {
			registered[id] = true
			excluded[id] = ex != 0
		}
	}
	er.Close()
	visited := map[string]bool{}
	vr, err := r.db.Query(`SELECT DISTINCT site_customer_id FROM sales_activities
		WHERE sales_id=? AND activity_method=? AND COALESCE(site_customer_id,'')<>'' AND activity_date<=?`, salesID, model.SalesActMethodVisit, today)
	if err != nil {
		return err
	}
	for vr.Next() {
		var id string
		if vr.Scan(&id) == nil {
			visited[id] = true
		}
	}
	vr.Close()
	for i := range all {
		planIdx[all[i].PlanID] = &all[i]
	}
	sr, err := r.db.Query(`SELECT s.plan_id, s.customer_id FROM sales_plan_sites s JOIN sales_plans p ON p.plan_id=s.plan_id WHERE p.sales_id=? ORDER BY s.rowid`, salesID)
	if err != nil {
		return err
	}
	var ids []string
	seen := map[string]bool{}
	for sr.Next() {
		var pid, cid string
		if sr.Scan(&pid, &cid) != nil {
			continue
		}
		if p := planIdx[pid]; p != nil {
			p.Sites = append(p.Sites, model.SalesPlanSite{CustomerID: cid, Excluded: excluded[cid], Visited: visited[cid]})
			if !seen[cid] {
				seen[cid] = true
				ids = append(ids, cid)
			}
		}
	}
	sr.Close()
	opts, _ := NewCustomerRepo(r.db).LookupOnlyIDs(ids)
	names := map[string]CustomerOption{}
	for _, o := range opts {
		names[o.ID] = o
	}
	for i := range all {
		p := &all[i]
		for j := range p.Sites {
			st := &p.Sites[j]
			if o, ok := names[st.CustomerID]; ok && o.Name != "" {
				st.Name = o.Name
			} else {
				st.Name, st.NameMissing = model.SalesSiteNameMissing, true
			}
			if !st.Excluded {
				p.SitesTotal++
				if st.Visited {
					p.SitesDone++
				}
			}
		}
		p.Pct, p.AllVisited, p.Late, p.LateDays = model.SalesPlanProgress(p.DueDate, p.SitesTotal, p.SitesDone, today)
		plansBy[p.PackageID] = append(plansBy[p.PackageID], *p)
	}
	_ = registered
	for i := range phases {
		for j := range phases[i].Packages {
			k := &phases[i].Packages[j]
			if k.TrackMode != model.SSModeSite {
				continue
			}
			k.Plans = plansBy[k.PackageID]
			uniq, uniqDone := map[string]bool{}, map[string]bool{}
			for _, p := range k.Plans {
				if p.Late {
					k.LatePlans++
				}
				for _, st := range p.Sites {
					if st.Excluded {
						continue
					}
					uniq[st.CustomerID] = true
					if st.Visited {
						uniqDone[st.CustomerID] = true
					}
				}
			}
			k.SitesTotal, k.SitesDone = len(uniq), len(uniqDone)
		}
	}
	return nil
}

func ssTruncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func (r *SalesRepo) ssPhase(salesID, phaseID string) (*model.SalesPhase, error) {
	var p model.SalesPhase
	p.SalesID = salesID
	err := r.db.QueryRow(`SELECT phase_id, name, sort_order, weight, plan_start, plan_end, status, note FROM sales_phases WHERE phase_id=? AND sales_id=?`,
		strings.TrimSpace(phaseID), salesID).Scan(&p.PhaseID, &p.Name, &p.SortOrder, &p.Weight, &p.PlanStart, &p.PlanEnd, &p.Status, &p.Note)
	if err == sql.ErrNoRows {
		return nil, errSSNotFound
	}
	return &p, err
}

func (r *SalesRepo) ssPackage(salesID, pkgID string) (*model.SalesPackage, error) {
	var k model.SalesPackage
	k.SalesID = salesID
	err := r.db.QueryRow(`SELECT package_id, phase_id, name, sort_order, weight, track_mode, due_date, assignee_uid, status, done_date, next_note
		FROM sales_packages WHERE package_id=? AND sales_id=?`, strings.TrimSpace(pkgID), salesID).
		Scan(&k.PackageID, &k.PhaseID, &k.Name, &k.SortOrder, &k.Weight, &k.TrackMode, &k.DueDate, &k.AssigneeUID, &k.Status, &k.DoneDate, &k.NextNote)
	if err == sql.ErrNoRows {
		return nil, errSSNotFound
	}
	return &k, err
}

// OwnsSalesPackage package_id 가 이 영업 건의 하부 업무인가(활동 연결 검증용).
func (r *SalesRepo) OwnsSalesPackage(salesID, pkgID string) bool {
	_, err := r.ssPackage(strings.TrimSpace(salesID), pkgID)
	return err == nil
}

func (r *SalesRepo) nextSort(table, where string, args ...interface{}) int {
	var n int
	_ = r.db.QueryRow(`SELECT COALESCE(MAX(sort_order),0) FROM `+table+` WHERE `+where, args...).Scan(&n)
	return n + 1
}

// CreateSalesPhase 단계 추가. 맨 뒤에 붙인다.
func (r *SalesRepo) CreateSalesPhase(salesID, name, planStart, planEnd, note string, weight int, by string) (string, error) {
	name, err := model.SalesStructureNameOK("phase", name)
	if err != nil {
		return "", err
	}
	ps, pe, err := model.SalesStructureDatesOK(planStart, planEnd)
	if err != nil {
		return "", err
	}
	id := "SPH-" + uuid.NewString()
	_, err = r.db.Exec(`INSERT INTO sales_phases(phase_id, sales_id, name, sort_order, weight, plan_start, plan_end, note, created_by) VALUES(?,?,?,?,?,?,?,?,?)`,
		id, salesID, name, r.nextSort("sales_phases", "sales_id=?", salesID), model.SalesStructureWeight(weight), ps, pe, strings.TrimSpace(note), by)
	return id, err
}

// UpdateSalesPhase 단계 수정.
func (r *SalesRepo) UpdateSalesPhase(salesID, phaseID, name, planStart, planEnd, note string, weight int) error {
	if _, err := r.ssPhase(salesID, phaseID); err != nil {
		return err
	}
	name, err := model.SalesStructureNameOK("phase", name)
	if err != nil {
		return err
	}
	ps, pe, err := model.SalesStructureDatesOK(planStart, planEnd)
	if err != nil {
		return err
	}
	_, err = r.db.Exec(`UPDATE sales_phases SET name=?, plan_start=?, plan_end=?, note=?, weight=? WHERE phase_id=? AND sales_id=?`,
		name, ps, pe, strings.TrimSpace(note), model.SalesStructureWeight(weight), phaseID, salesID)
	return err
}

// linkedActivityCount 하부 업무에 연결된 활동 수(전체).
func (r *SalesRepo) linkedActivityCount(pkgID string) int {
	var n int
	_ = r.db.QueryRow(`SELECT COUNT(*) FROM sales_activities WHERE package_id=?`, pkgID).Scan(&n)
	return n
}

func errLinkedActs(name string, n int) error {
	return fmt.Errorf("「%s」에 활동 %d건이 연결되어 있어 삭제할 수 없습니다. 보류로 바꾸세요", name, n)
}

// DeleteSalesPhase 단계와 하위(하부 업무·작업 계획·사이트 연결)를 지운다. 연결된 활동이 있으면 거부.
func (r *SalesRepo) DeleteSalesPhase(salesID, phaseID string) error {
	if _, err := r.ssPhase(salesID, phaseID); err != nil {
		return err
	}
	rows, err := r.db.Query(`SELECT package_id, name FROM sales_packages WHERE phase_id=? AND sales_id=?`, phaseID, salesID)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return err
		}
		if n := r.linkedActivityCount(id); n > 0 {
			rows.Close()
			return errLinkedActs(name, n)
		}
		ids = append(ids, id)
	}
	rows.Close()
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if err := deletePackageTx(tx, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM sales_phases WHERE phase_id=? AND sales_id=?`, phaseID, salesID); err != nil {
		return err
	}
	return tx.Commit()
}

func deletePackageTx(tx *sql.Tx, pkgID string) error {
	if _, err := tx.Exec(`DELETE FROM sales_plan_sites WHERE plan_id IN (SELECT plan_id FROM sales_plans WHERE package_id=?)`, pkgID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM sales_plans WHERE package_id=?`, pkgID); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM sales_packages WHERE package_id=?`, pkgID)
	return err
}

// moveSort 같은 부모 안에서 위/아래로 한 칸 옮긴다. 정렬값은 1..n 으로 다시 매긴다.
func (r *SalesRepo) moveSort(table, idCol, where string, whereArg interface{}, id, dir string) error {
	rows, err := r.db.Query(`SELECT `+idCol+` FROM `+table+` WHERE `+where+` ORDER BY sort_order, created_at, `+idCol, whereArg)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var x string
		if err := rows.Scan(&x); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, x)
	}
	rows.Close()
	pos := -1
	for i, x := range ids {
		if x == id {
			pos = i
		}
	}
	if pos < 0 {
		return errSSNotFound
	}
	to := pos - 1
	if dir == "down" {
		to = pos + 1
	}
	if to >= 0 && to < len(ids) {
		ids[pos], ids[to] = ids[to], ids[pos]
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, x := range ids {
		if _, err := tx.Exec(`UPDATE `+table+` SET sort_order=? WHERE `+idCol+`=?`, i+1, x); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *SalesRepo) MoveSalesPhase(salesID, phaseID, dir string) error {
	if _, err := r.ssPhase(salesID, phaseID); err != nil {
		return err
	}
	return r.moveSort("sales_phases", "phase_id", "sales_id=?", salesID, phaseID, dir)
}

func (r *SalesRepo) MoveSalesPackage(salesID, pkgID, dir string) error {
	k, err := r.ssPackage(salesID, pkgID)
	if err != nil {
		return err
	}
	return r.moveSort("sales_packages", "package_id", "phase_id=?", k.PhaseID, pkgID, dir)
}

// CopySalesPhase 같은 영업 건 안에서 단계를 복사한다. 하부 업무는 복제하되 상태는 auto(대기)로 두고,
// 활동 연결·작업 계획·사이트 연결은 가져오지 않는다.
func (r *SalesRepo) CopySalesPhase(salesID, phaseID, by string) (string, error) {
	src, err := r.ssPhase(salesID, phaseID)
	if err != nil {
		return "", err
	}
	tx, err := r.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	newID := "SPH-" + uuid.NewString()
	var order int
	_ = tx.QueryRow(`SELECT COALESCE(MAX(sort_order),0)+1 FROM sales_phases WHERE sales_id=?`, salesID).Scan(&order)
	if _, err := tx.Exec(`INSERT INTO sales_phases(phase_id, sales_id, name, sort_order, weight, plan_start, plan_end, status, note, created_by) VALUES(?,?,?,?,?,?,?, 'auto', ?, ?)`,
		newID, salesID, ssTruncate(src.Name, model.PhaseNameMax-5)+" (복사)", order, src.Weight, src.PlanStart, src.PlanEnd, src.Note, by); err != nil {
		return "", err
	}
	rows, err := tx.Query(`SELECT package_id, name, sort_order, weight, track_mode, due_date, assignee_uid, next_note FROM sales_packages WHERE phase_id=? AND sales_id=? ORDER BY sort_order, created_at, package_id`, phaseID, salesID)
	if err != nil {
		return "", err
	}
	type kid struct {
		id, name, mode, due, assignee, note string
		order, weight                       int
	}
	var kids []kid
	for rows.Next() {
		var k kid
		if err := rows.Scan(&k.id, &k.name, &k.order, &k.weight, &k.mode, &k.due, &k.assignee, &k.note); err != nil {
			rows.Close()
			return "", err
		}
		kids = append(kids, k)
	}
	rows.Close()
	for _, k := range kids {
		newPkg := "SPK-" + uuid.NewString()
		if _, err := tx.Exec(`INSERT INTO sales_packages(package_id, phase_id, sales_id, name, sort_order, weight, track_mode, due_date, assignee_uid, status, done_date, next_note, created_by)
			VALUES(?,?,?,?,?,?,?,?,?, 'auto', '', ?, ?)`,
			newPkg, newID, salesID, k.name, k.order, k.weight, k.mode, k.due, k.assignee, k.note, by); err != nil {
			return "", err
		}
		if k.mode == model.SSModeSite { // 작업 계획 틀(이름·기한)만 복사. 사이트 연결은 복사하지 않는다.
			if _, err := tx.Exec(`INSERT INTO sales_plans(plan_id, package_id, sales_id, name, due_date, sort_order)
				SELECT 'SPL-' || lower(hex(randomblob(16))), ?, sales_id, name, due_date, sort_order FROM sales_plans WHERE package_id=?`, newPkg, k.id); err != nil {
				return "", err
			}
		}
	}
	return newID, tx.Commit()
}

// SalesPackageForm 하부 업무 추가·수정 입력.
type SalesPackageForm struct {
	Name        string
	DueDate     string
	AssigneeUID string
	TrackMode   string
	Weight      int
	NextNote    string
}

func (f SalesPackageForm) normalized() (SalesPackageForm, error) {
	name, err := model.SalesStructureNameOK("package", f.Name)
	if err != nil {
		return f, err
	}
	due, _, err := model.SalesStructureDatesOK(f.DueDate, "")
	if err != nil {
		return f, fmt.Errorf("기한: %w", err)
	}
	mode := strings.TrimSpace(f.TrackMode)
	if mode == "" {
		mode = model.SSModeTask
	}
	if !model.ValidSSMode(mode) {
		return f, fmt.Errorf("추적 방식이 올바르지 않습니다")
	}
	f.Name, f.DueDate, f.TrackMode = name, due, mode
	f.Weight = model.SalesStructureWeight(f.Weight)
	f.AssigneeUID = strings.TrimSpace(f.AssigneeUID)
	f.NextNote = strings.TrimSpace(f.NextNote)
	return f, nil
}

func (r *SalesRepo) CreateSalesPackage(salesID, phaseID string, f SalesPackageForm, by string) (string, error) {
	if _, err := r.ssPhase(salesID, phaseID); err != nil {
		return "", err
	}
	f, err := f.normalized()
	if err != nil {
		return "", err
	}
	id := "SPK-" + uuid.NewString()
	_, err = r.db.Exec(`INSERT INTO sales_packages(package_id, phase_id, sales_id, name, sort_order, weight, track_mode, due_date, assignee_uid, next_note, created_by)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, id, phaseID, salesID, f.Name, r.nextSort("sales_packages", "phase_id=?", phaseID), f.Weight, f.TrackMode, f.DueDate, f.AssigneeUID, f.NextNote, by)
	return id, err
}

// UpdateSalesPackage 하부 업무 수정. 추적 방식은 활동·계획이 없을 때만 바꾼다.
func (r *SalesRepo) UpdateSalesPackage(salesID, pkgID string, f SalesPackageForm) error {
	cur, err := r.ssPackage(salesID, pkgID)
	if err != nil {
		return err
	}
	f, err = f.normalized()
	if err != nil {
		return err
	}
	if f.TrackMode != cur.TrackMode {
		if n := r.linkedActivityCount(pkgID); n > 0 {
			return fmt.Errorf("활동 %d건이 연결되어 있어 추적 방식을 바꿀 수 없습니다", n)
		}
		var plans int
		_ = r.db.QueryRow(`SELECT COUNT(*) FROM sales_plans WHERE package_id=?`, pkgID).Scan(&plans)
		if plans > 0 {
			return fmt.Errorf("작업 계획 %d건이 있어 추적 방식을 바꿀 수 없습니다", plans)
		}
	}
	_, err = r.db.Exec(`UPDATE sales_packages SET name=?, weight=?, track_mode=?, due_date=?, assignee_uid=?, next_note=? WHERE package_id=? AND sales_id=?`,
		f.Name, f.Weight, f.TrackMode, f.DueDate, f.AssigneeUID, f.NextNote, pkgID, salesID)
	return err
}

// DeleteSalesPackage 연결된 활동이 있으면 거부(보류로 바꾸게 한다).
func (r *SalesRepo) DeleteSalesPackage(salesID, pkgID string) error {
	k, err := r.ssPackage(salesID, pkgID)
	if err != nil {
		return err
	}
	if n := r.linkedActivityCount(pkgID); n > 0 {
		return errLinkedActs(k.Name, n)
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := deletePackageTx(tx, pkgID); err != nil {
		return err
	}
	return tx.Commit()
}

// SetSalesPackageDone 직접 완료 체크(on) / 완료 취소(off). 완료일은 기본 today, 수정 가능.
func (r *SalesRepo) SetSalesPackageDone(salesID, pkgID string, on bool, doneDate, today string) error {
	if _, err := r.ssPackage(salesID, pkgID); err != nil {
		return err
	}
	if !on {
		_, err := r.db.Exec(`UPDATE sales_packages SET status='auto', done_date='' WHERE package_id=? AND sales_id=?`, pkgID, salesID)
		return err
	}
	d, _, err := model.SalesStructureDatesOK(doneDate, "")
	if err != nil {
		return fmt.Errorf("완료일: %w", err)
	}
	if d == "" {
		d = today
	}
	_, err = r.db.Exec(`UPDATE sales_packages SET status='done', done_date=? WHERE package_id=? AND sales_id=?`, d, pkgID, salesID)
	return err
}

// SetSalesPackageHold 보류(on) / 보류 해제(off → auto).
func (r *SalesRepo) SetSalesPackageHold(salesID, pkgID string, on bool) error {
	if _, err := r.ssPackage(salesID, pkgID); err != nil {
		return err
	}
	st := model.SSAuto
	if on {
		st = model.SSHold
	}
	_, err := r.db.Exec(`UPDATE sales_packages SET status=?, done_date='' WHERE package_id=? AND sales_id=?`, st, pkgID, salesID)
	return err
}

// SalesStructureSummaries 여러 영업 건의 수행 구조 요약(목록·파이프라인 카드용). 단계가 없는 건은 맵에 없다.
// 단계가 있는 건만 골라 읽는다(목록이 수백 건이어도 쿼리는 그 건수만큼만 늘어난다).
func (r *SalesRepo) SalesStructureSummaries(salesIDs []string, today string) map[string]model.SalesStructureSummary {
	out := map[string]model.SalesStructureSummary{}
	ids := uniqueSiteIDs(salesIDs)
	var withPhases []string
	for start := 0; start < len(ids); start += 400 {
		end := start + 400
		if end > len(ids) {
			end = len(ids)
		}
		part := ids[start:end]
		args := make([]interface{}, 0, len(part))
		for _, id := range part {
			args = append(args, id)
		}
		rows, err := r.db.Query(`SELECT DISTINCT sales_id FROM sales_phases WHERE sales_id IN (`+lookupPlaceholders(len(part))+`)`, args...)
		if err != nil {
			return out
		}
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				withPhases = append(withPhases, id)
			}
		}
		rows.Close()
	}
	for _, id := range withPhases {
		if phases, err := r.LoadSalesStructure(id, today); err == nil && len(phases) > 0 {
			out[id] = model.SummarizeSalesStructure(phases)
		}
	}
	return out
}

// SalesPackageByID 하부 업무 한 건(영업 건 소속 확인 포함).
func (r *SalesRepo) SalesPackageByID(salesID, pkgID string) (*model.SalesPackage, error) {
	return r.ssPackage(strings.TrimSpace(salesID), pkgID)
}

// normalizeActivityPackage 활동의 package_id·plan_id 를 검증·정리한다(95-264).
// 다른 영업 건의 하부 업무는 거부한다. site 모드 하부 업무에서 사이트를 골랐으면 그 사이트가 속한 작업 계획을 자동 연결한다.
func (r *SalesRepo) normalizeActivityPackage(a *model.SalesActivity) error {
	a.PackageID, a.PlanID = strings.TrimSpace(a.PackageID), strings.TrimSpace(a.PlanID)
	if a.PackageID == "" {
		a.PlanID = ""
		return nil
	}
	k, err := r.ssPackage(strings.TrimSpace(a.SalesID), a.PackageID)
	if err != nil {
		return fmt.Errorf("이 영업 건의 수행 구조 하부 업무가 아닙니다")
	}
	if k.TrackMode != model.SSModeSite {
		a.PlanID = ""
		return nil
	}
	if site := strings.TrimSpace(a.SiteCustomerID); site != "" {
		var pid string
		err := r.db.QueryRow(`SELECT p.plan_id FROM sales_plans p JOIN sales_plan_sites s ON s.plan_id=p.plan_id
			WHERE p.package_id=? AND s.customer_id=? ORDER BY p.sort_order, p.created_at LIMIT 1`, a.PackageID, site).Scan(&pid)
		if err == nil {
			a.PlanID = pid
		} else {
			a.PlanID = ""
		}
		return nil
	}
	if a.PlanID != "" {
		var n int
		_ = r.db.QueryRow(`SELECT COUNT(*) FROM sales_plans WHERE plan_id=? AND package_id=?`, a.PlanID, a.PackageID).Scan(&n)
		if n == 0 {
			a.PlanID = ""
		}
	}
	return nil
}

// fillPackageLabels 활동 목록에 「단계 › 하부 업무」 표시 이름을 채운다(쿼리 한 번).
func (r *SalesRepo) fillPackageLabels(acts []model.SalesActivity) {
	seen := map[string]bool{}
	var ids []string
	for _, a := range acts {
		if id := strings.TrimSpace(a.PackageID); id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return
	}
	labels := map[string]string{}
	for start := 0; start < len(ids); start += 400 {
		end := start + 400
		if end > len(ids) {
			end = len(ids)
		}
		part := ids[start:end]
		args := make([]interface{}, 0, len(part))
		for _, id := range part {
			args = append(args, id)
		}
		rows, err := r.db.Query(`SELECT k.package_id, p.name, k.name FROM sales_packages k JOIN sales_phases p ON p.phase_id=k.phase_id
			WHERE k.package_id IN (`+lookupPlaceholders(len(part))+`)`, args...)
		if err != nil {
			return
		}
		for rows.Next() {
			var id, ph, kn string
			if rows.Scan(&id, &ph, &kn) == nil {
				labels[id] = ph + " › " + kn
			}
		}
		rows.Close()
	}
	for i := range acts {
		if l, ok := labels[acts[i].PackageID]; ok {
			acts[i].PackageLabel = l
		}
	}
}

// ActivePackageChoices 활동 폼의 「수행 구조 하부 업무」 선택지(완료·보류 제외). 「단계 › 하부 업무」 형식.
type SalesPackageChoice struct {
	PackageID string
	Label     string
	SiteMode  bool
}

func (r *SalesRepo) ActivePackageChoices(salesID string) []SalesPackageChoice {
	rows, err := r.db.Query(`SELECT k.package_id, p.name, k.name, k.track_mode FROM sales_packages k
		JOIN sales_phases p ON p.phase_id=k.phase_id
		WHERE k.sales_id=? AND k.status='auto' AND p.status<>'hold' AND p.status<>'done'
		ORDER BY p.sort_order, p.created_at, k.sort_order, k.created_at`, strings.TrimSpace(salesID))
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []SalesPackageChoice
	for rows.Next() {
		var c SalesPackageChoice
		var ph, kn, mode string
		if rows.Scan(&c.PackageID, &ph, &kn, &mode) == nil {
			c.Label, c.SiteMode = ph+" › "+kn, mode == model.SSModeSite
			out = append(out, c)
		}
	}
	return out
}

// OverduePackage 영업 대시보드 「수행 지연」 한 줄.
type OverduePackage struct {
	SalesID     string
	SalesNo     string
	SalesName   string
	PhaseName   string
	PackageName string
	DueDate     string
	LateDays    int
}

// OverduePackages 진행 중(종료 아님)인 영업 건의 지연 하부 업무. ownerID 가 비어 있지 않으면 그 사람이 영업 담당인 건만.
// 지연 판정은 model.PackageState 를 그대로 쓴다. 기한이 오래된 순으로 limit 건.
func (r *SalesRepo) OverduePackages(ownerID, today string, limit int) ([]OverduePackage, int) {
	q := `SELECT DISTINCT s.sales_id FROM sales_packages k JOIN sales_projects s ON s.sales_id=k.sales_id
		WHERE s.stage<>'closed' AND k.status='auto' AND k.due_date<>'' AND k.due_date<?`
	args := []interface{}{today}
	if ownerID = strings.TrimSpace(ownerID); ownerID != "" {
		q += ` AND (s.sales_owner_id=? OR EXISTS (SELECT 1 FROM sales_project_owners _so WHERE _so.sales_id=s.sales_id AND _so.user_id=?))`
		args = append(args, ownerID, ownerID)
	}
	rows, err := r.db.Query(q, args...)
	if err != nil {
		return nil, 0
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	var out []OverduePackage
	for _, id := range ids {
		phases, err := r.LoadSalesStructure(id, today)
		if err != nil {
			continue
		}
		var no, name string
		_ = r.db.QueryRow(`SELECT COALESCE(sales_no,''), name FROM sales_projects WHERE sales_id=?`, id).Scan(&no, &name)
		for _, ph := range phases {
			for _, k := range ph.Packages {
				if k.View.Late {
					out = append(out, OverduePackage{SalesID: id, SalesNo: no, SalesName: name, PhaseName: ph.Name, PackageName: k.Name, DueDate: k.DueDate, LateDays: k.View.LateDays})
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].LateDays != out[j].LateDays {
			return out[i].LateDays > out[j].LateDays
		}
		return out[i].PackageName < out[j].PackageName
	})
	total := len(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, total
}

// ---- 작업 계획(95-264 3단계) ----

func (r *SalesRepo) ssPlan(salesID, planID string) (pkgID string, err error) {
	err = r.db.QueryRow(`SELECT package_id FROM sales_plans WHERE plan_id=? AND sales_id=?`, strings.TrimSpace(planID), strings.TrimSpace(salesID)).Scan(&pkgID)
	if err != nil {
		return "", errSSNotFound
	}
	return pkgID, nil
}

// CreateSalesPlan site 모드 하부 업무 아래에 작업 계획을 만든다. 대상 사이트는 이 영업 건에 등록된 사이트만 허용한다.
func (r *SalesRepo) CreateSalesPlan(salesID, pkgID, name, due string, siteIDs []string) (string, error) {
	k, err := r.ssPackage(salesID, pkgID)
	if err != nil {
		return "", err
	}
	if k.TrackMode != model.SSModeSite {
		return "", fmt.Errorf("작업 계획은 「사이트 방문」 방식의 하부 업무에만 만들 수 있습니다")
	}
	name, err = model.SalesStructureNameOK("plan", name)
	if err != nil {
		return "", err
	}
	due, _, err = model.SalesStructureDatesOK(due, "")
	if err != nil {
		return "", fmt.Errorf("기한: %w", err)
	}
	siteIDs = uniqueSiteIDs(siteIDs)
	if err := r.assertPlanSites(salesID, siteIDs); err != nil {
		return "", err
	}
	tx, err := r.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	id := "SPL-" + uuid.NewString()
	var order int
	_ = tx.QueryRow(`SELECT COALESCE(MAX(sort_order),0)+1 FROM sales_plans WHERE package_id=?`, pkgID).Scan(&order)
	if _, err := tx.Exec(`INSERT INTO sales_plans(plan_id, package_id, sales_id, name, due_date, sort_order) VALUES(?,?,?,?,?,?)`, id, pkgID, salesID, name, due, order); err != nil {
		return "", err
	}
	if err := insertPlanSitesTx(tx, id, siteIDs); err != nil {
		return "", err
	}
	return id, tx.Commit()
}

func (r *SalesRepo) assertPlanSites(salesID string, ids []string) error {
	for start := 0; start < len(ids); start += 400 {
		end := start + 400
		if end > len(ids) {
			end = len(ids)
		}
		part := ids[start:end]
		args := []interface{}{salesID}
		for _, id := range part {
			args = append(args, id)
		}
		var n int
		if err := r.db.QueryRow(`SELECT COUNT(*) FROM sales_project_sites WHERE sales_id=? AND customer_id IN (`+placeholders(len(part))+`)`, args...).Scan(&n); err != nil {
			return err
		}
		if n != len(part) {
			return fmt.Errorf("이 영업 건에 등록되지 않은 사이트가 있습니다. 먼저 「대상 사이트」에 추가하세요")
		}
	}
	return nil
}

func insertPlanSitesTx(tx *sql.Tx, planID string, ids []string) error {
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO sales_plan_sites(plan_id, customer_id) VALUES(?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, id := range ids {
		if _, err := stmt.Exec(planID, id); err != nil {
			return err
		}
	}
	return nil
}

// UpdateSalesPlan 이름·기한 수정.
func (r *SalesRepo) UpdateSalesPlan(salesID, planID, name, due string) error {
	if _, err := r.ssPlan(salesID, planID); err != nil {
		return err
	}
	name, err := model.SalesStructureNameOK("plan", name)
	if err != nil {
		return err
	}
	due, _, err = model.SalesStructureDatesOK(due, "")
	if err != nil {
		return fmt.Errorf("기한: %w", err)
	}
	_, err = r.db.Exec(`UPDATE sales_plans SET name=?, due_date=? WHERE plan_id=? AND sales_id=?`, name, due, planID, salesID)
	return err
}

// SetSalesPlanSites 대상 사이트를 통째로 바꾼다. 활동이 plan_id 로 연결된 사이트를 빼면 그 활동의 plan_id 를 비운다.
func (r *SalesRepo) SetSalesPlanSites(salesID, planID string, siteIDs []string) error {
	if _, err := r.ssPlan(salesID, planID); err != nil {
		return err
	}
	siteIDs = uniqueSiteIDs(siteIDs)
	if err := r.assertPlanSites(salesID, siteIDs); err != nil {
		return err
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM sales_plan_sites WHERE plan_id=?`, planID); err != nil {
		return err
	}
	if err := insertPlanSitesTx(tx, planID, siteIDs); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE sales_activities SET plan_id=NULL WHERE plan_id=? AND COALESCE(site_customer_id,'') NOT IN (SELECT customer_id FROM sales_plan_sites WHERE plan_id=?)`, planID, planID); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteSalesPlan 작업 계획 삭제. 방문 활동은 그대로 두고 plan_id 만 비운다(방문 기록은 사이트 기준이라 사라지지 않는다).
func (r *SalesRepo) DeleteSalesPlan(salesID, planID string) error {
	if _, err := r.ssPlan(salesID, planID); err != nil {
		return err
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`UPDATE sales_activities SET plan_id=NULL WHERE plan_id=?`,
		`DELETE FROM sales_plan_sites WHERE plan_id=?`,
		`DELETE FROM sales_plans WHERE plan_id=?`,
	} {
		if _, err := tx.Exec(q, planID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PlanUnvisitedSites 작업 계획의 미방문(제외 아님) 사이트 ID. 「미방문 사이트 방문 등록」에 쓴다.
func (r *SalesRepo) PlanUnvisitedSites(salesID, planID, today string) ([]string, error) {
	pkg, err := r.ssPlan(salesID, planID)
	if err != nil {
		return nil, err
	}
	phases, err := r.LoadSalesStructure(salesID, today)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, ph := range phases {
		for _, k := range ph.Packages {
			if k.PackageID != pkg {
				continue
			}
			for _, p := range k.Plans {
				if p.PlanID != planID {
					continue
				}
				for _, s := range p.Sites {
					if !s.Excluded && !s.Visited {
						out = append(out, s.CustomerID)
					}
				}
			}
		}
	}
	return out, nil
}
