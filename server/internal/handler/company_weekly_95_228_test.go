package handler

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/appclock"
	"customer-support/internal/repository"
)

func newWeekly228(t *testing.T) (*StatsHandler, string) {
	t.Helper()
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "w228.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	restore := appclock.SetFixed(time.Date(2026, 12, 1, 9, 0, 0, 0, time.Local))
	t.Cleanup(restore)
	h := New(db)
	key, err := h.Stats.repo.InsertWeeklyReportRow(repository.WeeklyReportRowInput{OrgID: "O01", DisplayName: "제천시립도서관", Kind: "project", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	return h.Stats, key
}

func doc228(rowKey string, team string, manual ...string) repository.CompanyWeeklyDoc {
	d := repository.CompanyWeeklyDoc{Rows: map[string]repository.CompanyWeeklySavedRow{}}
	if team != "" {
		d.TeamDone = repository.SplitWeeklyLines(team)
	}
	var ls []repository.CompanyWeeklyLine
	for _, m := range manual {
		ls = append(ls, repository.CompanyWeeklyLine{Text: m, Manual: true})
	}
	if len(ls) > 0 {
		d.Rows[rowKey] = repository.CompanyWeeklySavedRow{DoneLines: ls}
	}
	return d
}

// 저장 직후 마지막 저장 시각을 지정한 값으로 되돌려 「실적 주 시작 전 저장」 상황을 만든다.
func put228(t *testing.T, s *StatsHandler, anchor string, d repository.CompanyWeeklyDoc, updated string, rawActualFrom bool) {
	t.Helper()
	content := repository.EncodeCompanyWeeklyDoc(d)
	if err := s.repo.UpsertCompanyWeeklyReport("O01", anchor, "시트", content, "t", repository.CompanyWeeklyUpsertSave); err != nil {
		t.Fatal(err)
	}
	if rawActualFrom { // 기록 전 문서 흉내: actual_from 을 지운다
		cur, _ := s.repo.GetCompanyWeeklyReport("O01", anchor)
		dd := repository.ParseCompanyWeeklyDoc(cur.ContentJSON)
		dd.ActualFrom = ""
		if _, err := s.repo.DB().Exec(`UPDATE company_weekly_reports SET content_json=? WHERE report_id=?`, repository.EncodeCompanyWeeklyDoc(dd), cur.ReportID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.repo.DB().Exec(`UPDATE company_weekly_reports SET updated_at=? WHERE org_id='O01' AND week_anchor=?`, updated, anchor); err != nil {
		t.Fatal(err)
	}
}

func TestActualFromStampedOnSave228(t *testing.T) {
	s, key := newWeekly228(t)
	put228(t, s, "2026-11-30", doc228(key, "팀 글"), "2026-11-30 08:00:00", false)
	cur, _ := s.repo.GetCompanyWeeklyReport("O01", "2026-11-30")
	if got := repository.ParseCompanyWeeklyDoc(cur.ContentJSON).ActualFrom; got != "2026-11-23" {
		t.Fatalf("actual_from=%q want 2026-11-23", got)
	}
	// 이미 기록된 값은 덮어쓰지 않는다(복사된 문서가 원래 주를 기억)
	d := doc228(key, "복사본")
	d.ActualFrom = "2026-11-09"
	put228(t, s, "2026-11-23", d, "2026-11-16 18:11:05", false)
	cur, _ = s.repo.GetCompanyWeeklyReport("O01", "2026-11-23")
	if got := repository.ParseCompanyWeeklyDoc(cur.ContentJSON).ActualFrom; got != "2026-11-09" {
		t.Fatalf("복사 문서 actual_from=%q want 2026-11-09", got)
	}
}

func TestStaleDocNoticeAndNoLineMerge228(t *testing.T) {
	s, key := newWeekly228(t)
	// 11/23 키(실적 11/16~11/22) 문서인데 11/09주용으로 기록됨 → 안내 + 저장 줄 병합 안 함
	d := doc228(key, "팀 글", "예전 주 수기 줄")
	d.ActualFrom = "2026-11-09"
	put228(t, s, "2026-11-23", d, "2026-11-16 18:11:05", false)
	wm := time.Date(2026, 11, 23, 0, 0, 0, 0, time.Local)
	v, err := buildWeeklyReportView(s.repo, "O01", wm, false)
	if err != nil {
		t.Fatal(err)
	}
	if !v.ActualStale || v.ActualStaleLabel != "11.09~11.15" {
		t.Fatalf("stale=%v label=%q", v.ActualStale, v.ActualStaleLabel)
	}
	if len(v.TeamDone) == 0 {
		t.Fatal("팀 전체 글은 자동 삭제하지 않는다")
	}
	for _, c := range v.Cards {
		for _, l := range c.Done {
			if strings.Contains(l.Text, "예전 주 수기 줄") {
				t.Fatal("다른 주용 저장 줄이 병합됨")
			}
		}
	}
	// 같은 주 기록이면 안내 없음 + 저장 줄 표시
	d2 := doc228(key, "팀 글", "이번 주 수기 줄")
	d2.ActualFrom = "2026-11-16"
	put228(t, s, "2026-11-23", d2, "2026-11-20 10:00:00", false)
	v2, _ := buildWeeklyReportView(s.repo, "O01", wm, false)
	if v2.ActualStale {
		t.Fatal("같은 주인데 안내가 뜸")
	}
	found := false
	for _, c := range v2.Cards {
		for _, l := range c.Done {
			if strings.Contains(l.Text, "이번 주 수기 줄") {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("같은 주 저장 줄이 보이지 않음")
	}
	// 기록 전 문서는 기존 동작(안내 없음)
	put228(t, s, "2026-11-23", doc228(key, "x", "옛 수기 줄"), "2026-11-20 10:00:00", true)
	v3, _ := buildWeeklyReportView(s.repo, "O01", wm, false)
	if v3.ActualStale {
		t.Fatal("기록 전 문서는 안내 대상이 아님")
	}
}

func moveItem228(t *testing.T, s *StatsHandler, from string) repository.WeeklyMoveItem {
	t.Helper()
	plan, err := s.repo.PlanWeeklyAnchorMoves()
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range plan {
		if it.FromAnchor == from {
			return it
		}
	}
	t.Fatalf("후보에 %s 없음: %v", from, plan)
	return repository.WeeklyMoveItem{}
}

func TestMoveToolMovePreviewApplyUndo228(t *testing.T) {
	s, key := newWeekly228(t)
	// 11/30 키 문서(실적 11/23주 시작일에 저장) = 한 주 앞 글. 대상 11/23 문서는 자동 집계만 있고 확정 상태.
	put228(t, s, "2026-11-30", doc228(key, "워크숍 진행", "제천 수기"), "2026-11-23 08:20:00", true)
	other := doc228(key, "")
	put228(t, s, "2026-11-23", other, "2026-11-21 00:00:05", false)
	if err := s.repo.UpsertCompanyWeeklyReport("O01", "2026-11-23", "시트", mustContent(t, s, "2026-11-23"), "t", repository.CompanyWeeklyUpsertConfirm); err != nil {
		t.Fatal(err)
	}
	// 다른 조직 문서는 후보에도 변화에도 없어야 한다(O02 문서)
	if _, err := s.repo.DB().Exec(`INSERT INTO company_weekly_reports(report_id,org_id,week_anchor,sheet_name,status,content_json,updated_by,updated_at)
		VALUES ('R-O02','O02','2026-11-30','s','draft',?, 't','2026-11-23 08:00:00')`,
		repository.EncodeCompanyWeeklyDoc(doc228(key, "다른 팀 글", "다른 팀 수기"))); err != nil {
		t.Fatal(err)
	}
	before02, _ := s.repo.GetCompanyWeeklyReport("O02", "2026-11-30")

	it := moveItem228(t, s, "2026-11-30")
	if it.OrgID != "O01" || it.Action != repository.WeeklyMoveActMerge || it.ToAnchor != "2026-11-23" || it.ManualLines != 1 {
		t.Fatalf("미리보기=%+v", it)
	}
	// 미리보기는 쓰지 않는다
	if cur, _ := s.repo.GetCompanyWeeklyReport("O01", "2026-11-30"); !strings.Contains(cur.ContentJSON, "워크숍 진행") {
		t.Fatal("미리보기가 문서를 바꿈")
	}
	// 선택하지 않은 O02 는 적용 대상이 아니다
	batch, n, err := s.repo.ApplyWeeklyAnchorMoves("관리자", []string{it.Key})
	if err != nil || n != 1 {
		t.Fatalf("apply n=%d err=%v", n, err)
	}
	src, _ := s.repo.GetCompanyWeeklyReport("O01", "2026-11-30")
	dst, _ := s.repo.GetCompanyWeeklyReport("O01", "2026-11-23")
	sd, dd := repository.ParseCompanyWeeklyDoc(src.ContentJSON), repository.ParseCompanyWeeklyDoc(dst.ContentJSON)
	if len(sd.TeamDone) != 0 || len(sd.Rows[key].DoneLines) != 0 {
		t.Fatalf("원본에서 빠지지 않음: %+v", sd)
	}
	if len(dd.TeamDone) != 1 || dd.TeamDone[0].Text != "워크숍 진행" || len(dd.Rows[key].DoneLines) != 1 || dd.Rows[key].DoneLines[0].Text != "제천 수기" {
		t.Fatalf("대상에 안 들어감: %+v", dd)
	}
	if dst.Status != repository.CompanyWeeklyStatusDraft {
		t.Fatalf("확정 문서 내용이 바뀌면 작성 중으로: %s", dst.Status)
	}
	if after02, _ := s.repo.GetCompanyWeeklyReport("O02", "2026-11-30"); after02.ContentJSON != before02.ContentJSON {
		t.Fatal("다른 조직 문서가 바뀜")
	}
	// 되돌리기
	done, skipped, err := s.repo.UndoWeeklyAnchorMoves(batch)
	if err != nil || done != 1 || skipped != 0 {
		t.Fatalf("undo %d/%d %v", done, skipped, err)
	}
	src2, _ := s.repo.GetCompanyWeeklyReport("O01", "2026-11-30")
	dst2, _ := s.repo.GetCompanyWeeklyReport("O01", "2026-11-23")
	if src2.ContentJSON != src0(t, src, s, batch) || dst2.Status != repository.CompanyWeeklyStatusConfirmed {
		t.Fatalf("되돌리기 불완전 status=%s", dst2.Status)
	}
	if !strings.Contains(src2.ContentJSON, "워크숍 진행") {
		t.Fatal("원본 글이 복원되지 않음")
	}
}

func mustContent(t *testing.T, s *StatsHandler, anchor string) string {
	cur, err := s.repo.GetCompanyWeeklyReport("O01", anchor)
	if err != nil {
		t.Fatal(err)
	}
	return cur.ContentJSON
}

// 되돌린 원본은 이동 전 content 와 같아야 한다(로그에서 읽는다).
func src0(t *testing.T, _ repository.CompanyWeeklyReport, s *StatsHandler, batch string) string {
	var v string
	if err := s.repo.DB().QueryRow(`SELECT before_from FROM weekly_report_moves WHERE batch_id=?`, batch).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestMoveToolCreatesTargetAndUndoDeletes228(t *testing.T) {
	s, key := newWeekly228(t)
	put228(t, s, "2026-11-30", doc228(key, "신규 이동 글"), "2026-11-23 08:20:00", true)
	it := moveItem228(t, s, "2026-11-30")
	if it.Action != repository.WeeklyMoveActMove {
		t.Fatalf("action=%s", it.Action)
	}
	batch, n, err := s.repo.ApplyWeeklyAnchorMoves("관리자", []string{it.Key})
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	dst, _ := s.repo.GetCompanyWeeklyReport("O01", "2026-11-23")
	if dst.ReportID == "" || !strings.Contains(dst.ContentJSON, "신규 이동 글") || !strings.Contains(dst.ContentJSON, `"actual_from":"2026-11-16"`) {
		t.Fatalf("대상 생성 실패: %+v", dst)
	}
	if _, _, err := s.repo.UndoWeeklyAnchorMoves(batch); err != nil {
		t.Fatal(err)
	}
	if dst, _ = s.repo.GetCompanyWeeklyReport("O01", "2026-11-23"); dst.ReportID != "" {
		t.Fatal("되돌리기가 새로 만든 문서를 지우지 않음")
	}
}

func TestMoveToolConflictAndDupAndUndoGuard228(t *testing.T) {
	s, key := newWeekly228(t)
	// 충돌: 대상 주에 다른 팀 글이 이미 있음
	put228(t, s, "2026-11-30", doc228(key, "A 글"), "2026-11-23 08:20:00", true)
	put228(t, s, "2026-11-23", doc228(key, "B 글"), "2026-11-20 10:00:00", false)
	it := moveItem228(t, s, "2026-11-30")
	if it.Action != repository.WeeklyMoveActConflict || it.Selectable() {
		t.Fatalf("충돌이어야 함: %+v", it)
	}
	if _, n, _ := s.repo.ApplyWeeklyAnchorMoves("관리자", []string{it.Key}); n != 0 {
		t.Fatal("충돌 항목이 이동됨")
	}
	// 중복: 대상에 같은 글이 이미 있음
	put228(t, s, "2026-11-23", doc228(key, "A 글"), "2026-11-20 10:00:00", false)
	if it = moveItem228(t, s, "2026-11-30"); it.Action != repository.WeeklyMoveActDup {
		t.Fatalf("중복이어야 함: %+v", it)
	}
	// 되돌리기 보호: 이동 뒤 다시 수정되면 덮어쓰지 않는다
	put228(t, s, "2026-11-23", doc228(key, ""), "2026-11-20 10:00:00", false)
	it = moveItem228(t, s, "2026-11-30")
	batch, n, _ := s.repo.ApplyWeeklyAnchorMoves("관리자", []string{it.Key})
	if n != 1 {
		t.Fatalf("n=%d", n)
	}
	cur, _ := s.repo.GetCompanyWeeklyReport("O01", "2026-11-23")
	d := repository.ParseCompanyWeeklyDoc(cur.ContentJSON)
	d.TeamPlan = repository.SplitWeeklyLines("이동 뒤 새로 쓴 글")
	if err := s.repo.UpsertCompanyWeeklyReport("O01", "2026-11-23", "시트", repository.EncodeCompanyWeeklyDoc(d), "t", repository.CompanyWeeklyUpsertSave); err != nil {
		t.Fatal(err)
	}
	done, skipped, _ := s.repo.UndoWeeklyAnchorMoves(batch)
	if done != 0 || skipped != 1 {
		t.Fatalf("보호 실패 done=%d skipped=%d", done, skipped)
	}
}

func TestWeeklyMovePageRenders228(t *testing.T) {
	s, key := newWeekly228(t)
	put228(t, s, "2026-11-30", doc228(key, "화면 글", "화면 수기"), "2026-11-23 08:20:00", true)
	plan, _ := s.repo.PlanWeeklyAnchorMoves()
	batches, _ := s.repo.ListWeeklyMoveBatches()
	e := echo.New()
	e.Renderer = NewRenderer()
	rec := httptest.NewRecorder()
	c := e.NewContext(httptest.NewRequest(http.MethodGet, "/admin/weekly-move", nil), rec)
	if err := c.Render(http.StatusOK, "admin/weekly_move.html", map[string]interface{}{
		"Title": "t", "Active": NavSystem, "Plan": plan, "Batches": batches, "ActLabel": weeklyMoveActLabel,
	}); err != nil {
		t.Fatal(err)
	}
	body := rec.Body.String()
	for _, w := range []string{"data-wm-row", "data-wm-check", "2026-11-30 → 2026-11-23", "data-wm-apply"} {
		if !strings.Contains(body, w) {
			t.Errorf("화면에 %q 없음", w)
		}
	}
}

func TestStaleDocSaveDropsOldRows228(t *testing.T) {
	s, key := newWeekly228(t)
	d := doc228(key, "팀 글", "다른 주 수기")
	d.ActualFrom = "2026-11-09"
	put228(t, s, "2026-11-23", d, "2026-11-16 18:11:05", false)
	// 안내가 뜬 문서를 저장하면 다른 주 사업 줄은 새 주로 따라오지 않는다(팀 전체 글은 유지)
	cur, _ := s.repo.GetCompanyWeeklyReport("O01", "2026-11-23")
	doc := repository.ParseCompanyWeeklyDoc(cur.ContentJSON)
	p := repository.CompanyWeeklyPeriod(time.Date(2026, 11, 23, 0, 0, 0, 0, time.Local))
	if doc.ActualMatches(p.PrevFrom) {
		t.Fatalf("PrevFrom=%s 인데 일치로 판정", p.PrevFrom)
	}
}
