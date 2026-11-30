package repository

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// 95-228: 실적 주가 시작되기 전에 저장된(=한 주 앞 보고서 내용일 가능성이 큰) 문서의
// 팀 전체 글·사람이 쓴 사업 줄을 anchor-7 키로 옮기는 관리자 도구(미리보기→적용→되돌리기).
// 코드가 임의로 옮기지 않는다. 적용은 관리자가 고른 항목만, 이동 전후 문서를 로그에 남긴다.

const (
	WeeklyMoveActMove     = "move"     // 대상 문서가 없거나 비어 있어 그대로 옮김
	WeeklyMoveActMerge    = "merge"    // 대상 문서가 있어 팀 전체·사람 줄만 병합(자동 줄 유지)
	WeeklyMoveActDup      = "dup"      // 대상에 이미 같은 내용이 있어 옮길 것이 없음
	WeeklyMoveActConflict = "conflict" // 팀 전체가 서로 달라 이동하지 않음(목록에만 보고)
)

const weeklyMoveDDL = `CREATE TABLE IF NOT EXISTS weekly_report_moves (
	move_id            TEXT PRIMARY KEY,
	batch_id           TEXT NOT NULL,
	org_id             TEXT NOT NULL,
	from_anchor        TEXT NOT NULL,
	to_anchor          TEXT NOT NULL,
	action             TEXT NOT NULL,
	before_from        TEXT NOT NULL,
	before_from_status TEXT NOT NULL,
	before_to          TEXT,
	before_to_status   TEXT,
	after_from         TEXT NOT NULL,
	after_to           TEXT NOT NULL,
	applied_by         TEXT NOT NULL,
	applied_at         TEXT NOT NULL,
	undone_at          TEXT
)`

func ensureWeeklyMoveTable(db *sql.DB) error {
	if _, err := db.Exec(weeklyMoveDDL); err != nil {
		return err
	}
	_, err := db.Exec(`CREATE INDEX IF NOT EXISTS ix_weekly_moves_batch ON weekly_report_moves(batch_id)`)
	return err
}

type WeeklyMoveItem struct {
	Key         string // org|from_anchor
	OrgID       string
	FromAnchor  string
	ToAnchor    string
	FromUpdated string
	Action      string
	Reason      string
	TeamDoneN   int
	TeamPlanN   int
	ManualLines int
}

func (it WeeklyMoveItem) Selectable() bool {
	return it.Action == WeeklyMoveActMove || it.Action == WeeklyMoveActMerge
}

type WeeklyMoveBatch struct {
	BatchID   string
	AppliedBy string
	AppliedAt string
	Items     int
	Undone    int
}

func weeklyMoveKey(org, anchor string) string { return org + "|" + anchor }

func weeklyLineNorm(s string) string { return strings.Join(strings.Fields(s), " ") }

func weeklyHasLine(lines []CompanyWeeklyLine, text string) bool {
	n := weeklyLineNorm(text)
	for _, l := range lines {
		if weeklyLineNorm(l.Text) == n {
			return true
		}
	}
	return false
}

func weeklyTeamLines(lines []CompanyWeeklyLine) []CompanyWeeklyLine {
	var out []CompanyWeeklyLine
	for _, l := range lines {
		if strings.TrimSpace(l.Text) != "" {
			out = append(out, l)
		}
	}
	return out
}

func weeklyManualOnly(lines []CompanyWeeklyLine) []CompanyWeeklyLine {
	var out []CompanyWeeklyLine
	for _, l := range lines {
		if l.Manual && strings.TrimSpace(l.Text) != "" {
			out = append(out, l)
		}
	}
	return out
}

func weeklySameLines(a, b []CompanyWeeklyLine) bool {
	return JoinWeeklyLines(weeklyTeamLines(a)) == JoinWeeklyLines(weeklyTeamLines(b))
}

// weeklyMoveCompute 원본 문서의 옮길 부분을 대상 문서(없으면 빈 문서)에 얹은 결과와, 원본에서 뺀 결과를 만든다.
func weeklyMoveCompute(src CompanyWeeklyDoc, dst CompanyWeeklyDoc, dstExists bool) (newSrc, newDst CompanyWeeklyDoc, act, reason string, manualMoved int) {
	newSrc, newDst = cloneWeeklyDoc(src), cloneWeeklyDoc(dst)
	srcDone, srcPlan := weeklyTeamLines(src.TeamDone), weeklyTeamLines(src.TeamPlan)
	teamConflict := false
	teamMove := false
	for _, p := range []struct {
		s, d []CompanyWeeklyLine
	}{{srcDone, dst.TeamDone}, {srcPlan, dst.TeamPlan}} {
		if len(p.s) == 0 {
			continue
		}
		if len(weeklyTeamLines(p.d)) == 0 {
			teamMove = true
		} else if !weeklySameLines(p.s, p.d) {
			teamConflict = true
		}
	}
	if teamConflict {
		return src, dst, WeeklyMoveActConflict, "대상 주에 이미 다른 팀 전체 글이 있어 이동하지 않습니다", 0
	}
	if teamMove {
		if len(srcDone) > 0 && len(weeklyTeamLines(dst.TeamDone)) == 0 {
			newDst.TeamDone, newSrc.TeamDone = srcDone, nil
		}
		if len(srcPlan) > 0 && len(weeklyTeamLines(dst.TeamPlan)) == 0 {
			newDst.TeamPlan, newSrc.TeamPlan = srcPlan, nil
		}
	}
	for key, row := range src.Rows {
		dRow := newDst.Rows[key]
		sRow := newSrc.Rows[key]
		moved := false
		// 사람이 쓴 줄만 옮긴다. 대상에 같은 줄이 있으면 옮기지 않는다.
		for _, f := range []struct {
			from  []CompanyWeeklyLine
			toDst *[]CompanyWeeklyLine
			toSrc *[]CompanyWeeklyLine
		}{
			{row.DoneLines, &dRow.DoneLines, &sRow.DoneLines},
			{row.PlanLines, &dRow.PlanLines, &sRow.PlanLines},
		} {
			var keepSrc []CompanyWeeklyLine
			for _, l := range f.from {
				if !l.Manual || strings.TrimSpace(l.Text) == "" {
					keepSrc = append(keepSrc, l)
					continue
				}
				if weeklyHasLine(*f.toDst, l.Text) {
					keepSrc = append(keepSrc, l) // 이미 대상에 있음(중복) → 원본은 그대로 둔다
					continue
				}
				*f.toDst = append(*f.toDst, l)
				manualMoved++
				moved = true
			}
			*f.toSrc = keepSrc
		}
		if moved {
			newDst.Rows[key] = dRow
			newSrc.Rows[key] = sRow
		}
	}
	if !teamMove && manualMoved == 0 {
		return src, dst, WeeklyMoveActDup, "대상 주에 같은 내용이 이미 있어 옮길 것이 없습니다", 0
	}
	if dstExists {
		return newSrc, newDst, WeeklyMoveActMerge, "대상 주 문서에 팀 전체·사람이 쓴 줄만 더합니다(자동 줄 유지)", manualMoved
	}
	return newSrc, newDst, WeeklyMoveActMove, "대상 주 문서를 새로 만들어 옮깁니다", manualMoved
}

func cloneWeeklyDoc(d CompanyWeeklyDoc) CompanyWeeklyDoc {
	out := ParseCompanyWeeklyDoc(EncodeCompanyWeeklyDoc(d))
	if out.Rows == nil {
		out.Rows = map[string]CompanyWeeklySavedRow{}
	}
	return out
}

func weeklyHasHumanContent(d CompanyWeeklyDoc) (team, manual int) {
	team = len(weeklyTeamLines(d.TeamDone)) + len(weeklyTeamLines(d.TeamPlan))
	for _, r := range d.Rows {
		manual += len(weeklyManualOnly(r.DoneLines)) + len(weeklyManualOnly(r.PlanLines))
	}
	return
}

// PlanWeeklyAnchorMoves 실적 주 시작일 이전(포함)에 마지막 저장된 기록 전 문서를 후보로 미리보기 목록을 만든다. 쓰기 없음.
func (r *StatsRepo) PlanWeeklyAnchorMoves() ([]WeeklyMoveItem, error) {
	rows, err := r.db.Query(`SELECT org_id, week_anchor, COALESCE(content_json,''), COALESCE(updated_at,'')
		FROM company_weekly_reports ORDER BY org_id, week_anchor`)
	if err != nil {
		return nil, err
	}
	type cand struct{ org, anchor, content, upd string }
	var cands []cand
	for rows.Next() {
		var c cand
		if err := rows.Scan(&c.org, &c.anchor, &c.content, &c.upd); err != nil {
			rows.Close()
			return nil, err
		}
		cands = append(cands, c)
	}
	rows.Close()
	var out []WeeklyMoveItem
	for _, c := range cands {
		doc := ParseCompanyWeeklyDoc(c.content)
		if doc.ActualFrom != "" {
			continue // 이미 어느 주용인지 기록된 문서는 대상이 아니다
		}
		a, err := time.ParseInLocation("2006-01-02", c.anchor, time.Local)
		if err != nil || len(c.upd) < 10 {
			continue
		}
		actualFrom := a.AddDate(0, 0, -7).Format("2006-01-02")
		if c.upd[:10] > actualFrom {
			continue // 실적 주가 시작된 뒤에 저장 → 정상으로 본다
		}
		team, manual := weeklyHasHumanContent(doc)
		if team+manual == 0 {
			continue
		}
		to := a.AddDate(0, 0, -7).Format("2006-01-02")
		it := WeeklyMoveItem{
			Key: weeklyMoveKey(c.org, c.anchor), OrgID: c.org, FromAnchor: c.anchor, ToAnchor: to, FromUpdated: c.upd,
			TeamDoneN: len(weeklyTeamLines(doc.TeamDone)), TeamPlanN: len(weeklyTeamLines(doc.TeamPlan)),
		}
		dst, derr := r.GetCompanyWeeklyReport(c.org, to)
		if derr != nil {
			return nil, derr
		}
		dDoc := ParseCompanyWeeklyDoc(dst.ContentJSON)
		_, _, act, reason, n := weeklyMoveCompute(doc, dDoc, dst.ReportID != "")
		it.Action, it.Reason, it.ManualLines = act, reason, n
		out = append(out, it)
	}
	return out, nil
}

func weeklyReportStatus(r *StatsRepo, org, anchor string) (CompanyWeeklyReport, error) {
	return r.GetCompanyWeeklyReport(org, anchor)
}

// ApplyWeeklyAnchorMoves 관리자가 고른 항목(Key)만 옮긴다. 후보가 아니거나 이동 불가인 항목은 건너뛴다.
// 반환: 배치 ID, 적용 건수.
func (r *StatsRepo) ApplyWeeklyAnchorMoves(by string, keys []string) (string, int, error) {
	if err := ensureWeeklyMoveTable(r.db); err != nil {
		return "", 0, err
	}
	plan, err := r.PlanWeeklyAnchorMoves()
	if err != nil {
		return "", 0, err
	}
	want := map[string]bool{}
	for _, k := range keys {
		want[strings.TrimSpace(k)] = true
	}
	batch := uuid.NewString()
	now := time.Now().Format("2006-01-02 15:04:05")
	applied := 0
	for _, it := range plan {
		if !want[it.Key] || !it.Selectable() {
			continue
		}
		src, err := weeklyReportStatus(r, it.OrgID, it.FromAnchor)
		if err != nil || src.ReportID == "" {
			continue
		}
		dst, err := weeklyReportStatus(r, it.OrgID, it.ToAnchor)
		if err != nil {
			return batch, applied, err
		}
		sDoc, dDoc := ParseCompanyWeeklyDoc(src.ContentJSON), ParseCompanyWeeklyDoc(dst.ContentJSON)
		nSrc, nDst, act, _, _ := weeklyMoveCompute(sDoc, dDoc, dst.ReportID != "")
		if act != WeeklyMoveActMove && act != WeeklyMoveActMerge {
			continue
		}
		fa, _ := time.ParseInLocation("2006-01-02", it.FromAnchor, time.Local)
		ta, _ := time.ParseInLocation("2006-01-02", it.ToAnchor, time.Local)
		nSrc.ActualFrom = fa.AddDate(0, 0, -7).Format("2006-01-02")
		nDst.ActualFrom = ta.AddDate(0, 0, -7).Format("2006-01-02")
		afterFrom, afterTo := EncodeCompanyWeeklyDoc(nSrc), EncodeCompanyWeeklyDoc(nDst)

		tx, err := r.db.Begin()
		if err != nil {
			return batch, applied, err
		}
		srcStatus := downgradeStatus(src.Status)
		if _, err = tx.Exec(`UPDATE company_weekly_reports SET content_json=?, status=?, updated_by=?, updated_at=? WHERE report_id=?`,
			afterFrom, srcStatus, by, now, src.ReportID); err != nil {
			tx.Rollback()
			return batch, applied, err
		}
		var beforeTo, beforeToStatus interface{}
		if dst.ReportID == "" {
			sheet := CompanyWeeklyPeriod(ta).SheetNameDefault
			if _, err = tx.Exec(`INSERT INTO company_weekly_reports
				(report_id, org_id, week_anchor, sheet_name, status, content_json, confirmed_by, confirmed_at, updated_by, updated_at)
				VALUES (?,?,?,?,?,?,?,?,?,?)`,
				uuid.NewString(), it.OrgID, it.ToAnchor, sheet, CompanyWeeklyStatusDraft, afterTo, "", "", by, now); err != nil {
				tx.Rollback()
				return batch, applied, err
			}
		} else {
			beforeTo, beforeToStatus = dst.ContentJSON, dst.Status
			if _, err = tx.Exec(`UPDATE company_weekly_reports SET content_json=?, status=?, updated_by=?, updated_at=? WHERE report_id=?`,
				afterTo, downgradeStatus(dst.Status), by, now, dst.ReportID); err != nil {
				tx.Rollback()
				return batch, applied, err
			}
		}
		if _, err = tx.Exec(`INSERT INTO weekly_report_moves
			(move_id, batch_id, org_id, from_anchor, to_anchor, action, before_from, before_from_status, before_to, before_to_status, after_from, after_to, applied_by, applied_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			uuid.NewString(), batch, it.OrgID, it.FromAnchor, it.ToAnchor, act, src.ContentJSON, src.Status, beforeTo, beforeToStatus, afterFrom, afterTo, by, now); err != nil {
			tx.Rollback()
			return batch, applied, err
		}
		if err = tx.Commit(); err != nil {
			return batch, applied, err
		}
		applied++
	}
	return batch, applied, nil
}

// 확정 문서의 내용이 바뀌면 작성 중으로 되돌린다(저장 규칙과 같다).
func downgradeStatus(s string) string {
	if s == CompanyWeeklyStatusConfirmed {
		return CompanyWeeklyStatusDraft
	}
	return s
}

// UndoWeeklyAnchorMoves 배치의 이동을 되돌린다. 이동 뒤에 문서가 다시 바뀌었으면 그 항목은 건너뛴다.
// 반환: (되돌린 건수, 건너뛴 건수)
func (r *StatsRepo) UndoWeeklyAnchorMoves(batchID string) (int, int, error) {
	if err := ensureWeeklyMoveTable(r.db); err != nil {
		return 0, 0, err
	}
	rows, err := r.db.Query(`SELECT move_id, org_id, from_anchor, to_anchor, before_from, before_from_status,
		before_to, before_to_status, after_from, after_to
		FROM weekly_report_moves WHERE batch_id=? AND undone_at IS NULL ORDER BY applied_at`, batchID)
	if err != nil {
		return 0, 0, err
	}
	type mv struct {
		id, org, from, to, bFrom, bFromSt, aFrom, aTo string
		bTo, bToSt                                    sql.NullString
	}
	var list []mv
	for rows.Next() {
		var m mv
		if err := rows.Scan(&m.id, &m.org, &m.from, &m.to, &m.bFrom, &m.bFromSt, &m.bTo, &m.bToSt, &m.aFrom, &m.aTo); err != nil {
			rows.Close()
			return 0, 0, err
		}
		list = append(list, m)
	}
	rows.Close()
	now := time.Now().Format("2006-01-02 15:04:05")
	done, skipped := 0, 0
	for _, m := range list {
		src, err := r.GetCompanyWeeklyReport(m.org, m.from)
		if err != nil {
			return done, skipped, err
		}
		dst, err := r.GetCompanyWeeklyReport(m.org, m.to)
		if err != nil {
			return done, skipped, err
		}
		if src.ContentJSON != m.aFrom || dst.ContentJSON != m.aTo {
			skipped++ // 이동 뒤 누가 다시 고쳤다 → 덮어쓰지 않는다
			continue
		}
		tx, err := r.db.Begin()
		if err != nil {
			return done, skipped, err
		}
		if _, err = tx.Exec(`UPDATE company_weekly_reports SET content_json=?, status=?, updated_at=? WHERE report_id=?`,
			m.bFrom, m.bFromSt, now, src.ReportID); err != nil {
			tx.Rollback()
			return done, skipped, err
		}
		if m.bTo.Valid {
			_, err = tx.Exec(`UPDATE company_weekly_reports SET content_json=?, status=?, updated_at=? WHERE report_id=?`,
				m.bTo.String, m.bToSt.String, now, dst.ReportID)
		} else {
			_, err = tx.Exec(`DELETE FROM company_weekly_reports WHERE report_id=?`, dst.ReportID)
		}
		if err != nil {
			tx.Rollback()
			return done, skipped, err
		}
		if _, err = tx.Exec(`UPDATE weekly_report_moves SET undone_at=? WHERE move_id=?`, now, m.id); err != nil {
			tx.Rollback()
			return done, skipped, err
		}
		if err = tx.Commit(); err != nil {
			return done, skipped, err
		}
		done++
	}
	return done, skipped, nil
}

func (r *StatsRepo) ListWeeklyMoveBatches() ([]WeeklyMoveBatch, error) {
	if err := ensureWeeklyMoveTable(r.db); err != nil {
		return nil, err
	}
	rows, err := r.db.Query(`SELECT batch_id, MAX(applied_by), MAX(applied_at), COUNT(*), SUM(CASE WHEN undone_at IS NOT NULL THEN 1 ELSE 0 END)
		FROM weekly_report_moves GROUP BY batch_id ORDER BY MAX(applied_at) DESC LIMIT 20`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WeeklyMoveBatch
	for rows.Next() {
		var b WeeklyMoveBatch
		if err := rows.Scan(&b.BatchID, &b.AppliedBy, &b.AppliedAt, &b.Items, &b.Undone); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (it WeeklyMoveItem) String() string {
	return fmt.Sprintf("%s %s→%s %s", it.OrgID, it.FromAnchor, it.ToAnchor, it.Action)
}
