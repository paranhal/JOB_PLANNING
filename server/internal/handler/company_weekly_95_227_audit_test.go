package handler

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/xuri/excelize/v2"

	"customer-support/internal/appclock"
	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// §7 점검(95-227 지시서): 업무 회의 사업별 건수 = 보고서 카드 건수(같은 구간·같은 데이터).
func TestAudit227_MeetingAndReportCountsMatchPerProject(t *testing.T) {
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "audit227.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,short_name,is_active,sort_order) VALUES ('O03','O03','SI사업팀','SI',1,3)`,
		`INSERT INTO customers(customer_id,org_name,official_name,is_active,org_id) VALUES ('C1','해미초','해미초',1,'O03')`,
		`INSERT INTO work_projects(project_id,name,status,org_id,project_kind) VALUES ('WPX','일치성 사업','active','O03','maintenance')`,
		`INSERT INTO maintenance_plans(plan_id,plan_year,title,status,org_id) VALUES ('MP1',2026,'계획','approved','O03')`,
		`INSERT INTO maintenance_visits(visit_id,plan_id,visit_date,customer_id,product_type,completed,completed_date,assignee,project_id)
		 VALUES ('V1','MP1','2026-11-24','C1','KLAS',1,'2026-11-24','담당','WPX')`,
		`INSERT INTO as_receipts(as_id,as_number,customer_id,receipt_datetime,complete_datetime,status,org_id,project_id)
		 VALUES ('A1','R1','C1','2026-11-24 10:00:00','2026-11-25 14:00:00','completed','O03','WPX')`,
		`INSERT INTO work_tasks(task_id,work_type,title,status,org_id,project_id,work_date,complete_date,source_type,source_id,assignee) VALUES
		 ('TV1','maintenance','[점검]해미초','complete','O03','WPX','2026-11-24','2026-11-24','maintenance','V1','담당'),
		 ('TA1','as','[AS]해미초_R1','complete','O03','WPX','2026-11-25','2026-11-25','as','A1','담당'),
		 ('TD1','admin','행정업무','complete','O03','WPX','2026-11-26','2026-11-26','','','담당')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	restore := appclock.SetFixed(time.Date(2026, 11, 30, 8, 0, 0, 0, time.Local))
	defer restore()
	e := echo.New()
	e.Renderer = NewRenderer()
	h := New(db)
	mountWeeklyUI(e, h)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.GET("/meeting/board", h.Meeting.Board)
	if _, err := h.Stats.repo.InsertWeeklyReportRow(repository.WeeklyReportRowInput{OrgID: "O03", DisplayName: "일치성 사업", Kind: "project", ProjectID: "WPX", Active: true}); err != nil {
		t.Fatal(err)
	}
	// 보고서: 회의일 11/30 → 실적 11/23~11/29
	wm := time.Date(2026, 11, 30, 0, 0, 0, 0, time.Local)
	view, err := buildWeeklyReportView(h.Stats.repo, "O03", wm, false)
	if err != nil {
		t.Fatal(err)
	}
	rep := map[string][2]int{}
	for _, c := range view.Cards {
		if c.ProjectID != "WPX" {
			continue
		}
		for _, b := range c.StatBoxes {
			rep[b.Key] = [2]int{b.Done, b.Total}
		}
	}
	// 업무 회의: 같은 구간을 넘긴다
	rr := httptest.NewRecorder()
	rq := httptest.NewRequest(http.MethodGet, "/meeting/board?from=2026-11-23&to=2026-11-29&view=project", nil)
	rq.AddCookie(jwtCookieOrg(t, model.RoleOrgAdmin, "O03"))
	e.ServeHTTP(rr, rq)
	if rr.Code != http.StatusOK {
		t.Fatalf("업무 회의 %d", rr.Code)
	}
	txt := strings.Join(strings.Fields(regexp.MustCompile(`(?s)<script.*?</script>|<style.*?</style>|<[^>]+>`).ReplaceAllString(rr.Body.String(), " ")), " ")
	re := regexp.MustCompile(`WPX \d+건 .*?정기점검 방문 완료 (\d+) / 총 (\d+)건 .*?AS 방문/완료 방문 (\d+) · 완료 (\d+) .*?행정/지원 업무 (\d+)건 · 완료 (\d+)`)
	m := re.FindStringSubmatch(txt)
	if m == nil {
		t.Fatalf("업무 회의에서 사업 WPX 통계를 못 찾았다: %.400s", txt)
	}
	atoi := func(s string) int {
		n := 0
		for _, r := range s {
			n = n*10 + int(r-'0')
		}
		return n
	}
	meet := map[string][2]int{"mnt": {atoi(m[1]), atoi(m[2])}, "as": {atoi(m[4]), atoi(m[3])}, "admin": {atoi(m[6]), atoi(m[5])}}
	for _, k := range []string{"mnt", "as", "admin"} {
		if meet[k] != rep[k] {
			t.Errorf("%s 완료/총: 업무 회의 %v ≠ 보고서 %v (같은 구간 11/23~11/29)", k, meet[k], rep[k])
		}
	}
	if rep["mnt"][0] != 1 || rep["as"][0] != 1 || rep["admin"][0] != 1 {
		t.Fatalf("시드 기대값 오류 %v", rep)
	}
}

// §7: 실적 종료일 이후 업무는 실적에서 빼되, 차주 계획에는 그대로 들어간다.
func TestAudit227_FutureWorkInPlanNotInActual(t *testing.T) {
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "audit227b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,short_name,is_active,sort_order) VALUES ('O03','O03','SI사업팀','SI',1,3)`,
		`INSERT INTO work_projects(project_id,name,status,org_id,project_kind) VALUES ('WPX','계획 사업','active','O03','project')`,
		`INSERT INTO work_tasks(task_id,work_type,title,status,org_id,project_id,work_date,due_date,complete_date) VALUES
		 ('TDONE','admin','이번 주에 끝낸 일','complete','O03','WPX','2026-11-25','2026-11-25','2026-11-25'),
		 ('TFUT','admin','다음 주에 할 일','waiting','O03','WPX','2026-12-02','2026-12-02',NULL),
		 ('TFUTDONE','admin','미리 완료 입력한 일','complete','O03','WPX','2026-12-03','2026-12-03','2026-12-03')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	restore := appclock.SetFixed(time.Date(2026, 11, 27, 10, 0, 0, 0, time.Local)) // 금요일: 실적 11/23~11/27 임시 집계
	defer restore()
	repo := repository.NewStatsRepo(db)
	if _, err := repo.InsertWeeklyReportRow(repository.WeeklyReportRowInput{OrgID: "O03", DisplayName: "계획 사업", Kind: "project", ProjectID: "WPX", Active: true}); err != nil {
		t.Fatal(err)
	}
	view, err := buildWeeklyReportView(repo, "O03", time.Date(2026, 11, 30, 0, 0, 0, 0, time.Local), false)
	if err != nil {
		t.Fatal(err)
	}
	var done, plan []string
	for _, c := range view.Cards {
		if c.ProjectID != "WPX" {
			continue
		}
		for _, l := range c.Done {
			done = append(done, l.Text)
		}
		for _, l := range c.Plan {
			plan = append(plan, l.Text)
		}
	}
	joinDone, joinPlan := strings.Join(done, "|"), strings.Join(plan, "|")
	if !strings.Contains(joinDone, "이번 주에 끝낸 일") {
		t.Fatalf("실적에 이번 주 완료 업무가 없다 %q", joinDone)
	}
	if strings.Contains(joinDone, "미리 완료 입력한 일") || strings.Contains(joinDone, "다음 주에 할 일") {
		t.Fatalf("오늘 이후 날짜 업무가 실적에 들어갔다 %q", joinDone)
	}
	if !strings.Contains(joinPlan, "다음 주에 할 일") {
		t.Fatalf("차주 추진계획에 다음 주 업무가 없다 %q", joinPlan)
	}
}

// §7: 저장 키(회의일)와 화면 선택이 같다 — 같은 날짜를 고르면 저장된 보고서가 열린다. 엑셀·HWPX 파일명은 실적 주차·회의일.
func TestAudit227_SavedReportOpensBySameMeetingDateAndExportNames(t *testing.T) {
	v := setup205(t)
	oa := jwtCookieOrg(t, model.RoleOrgAdmin, "O03")
	// setup205 의 보고서(회의일 10/26 = 실적 10/19~10/25)를 만들어 저장한다
	if rr := v.do(t, "POST", "/stats/company-weekly/generate", url.Values{"week": {"2026-10-26"}, "org": {"O03"}}, oa); rr.Code != http.StatusSeeOther {
		t.Fatalf("생성 %d", rr.Code)
	}
	if saved, _ := v.h.Stats.repo.GetCompanyWeeklyReport("O03", "2026-10-26"); saved.ReportID == "" {
		t.Fatal("저장 키는 회의일(2026-10-26)이어야 한다")
	}
	if saved, _ := v.h.Stats.repo.GetCompanyWeeklyReport("O03", "2026-10-19"); saved.ReportID != "" {
		t.Fatal("실적 주 월요일(10/19)로 저장됐다")
	}
	body := v.do(t, "GET", "/stats/company-weekly?week=2026-10-26&org=O03&edit=0", nil, oa).Body.String()
	if !strings.Contains(body, "10월 4주차(실적)") || !strings.Contains(body, "실적 10.19(월)~10.25(일)") || !strings.Contains(body, "회의일 10/26") {
		t.Fatal("저장된 보고서 화면 헤더가 회의일·실적 기준이 아니다")
	}
	x := v.do(t, "GET", "/stats/company-weekly/export?week=2026-10-26&org=O03&scope=team", nil, oa)
	cd := x.Header().Get("Content-Disposition")
	// 파일명·시트 이름 기본값은 실적 주 기준(회의일 10/26 → 실적 10월 4주차). 회의일 주차(10월 5주차)가 들어가면 안 된다.
	if dec, _ := url.QueryUnescape(cd); x.Code != http.StatusOK || !strings.Contains(cd, "w4") || !strings.Contains(dec, "2610_4주차") || strings.Contains(dec, "5주차") {
		t.Fatalf("엑셀 파일명은 실적 주차 기준이어야 한다 %q", cd)
	}
}

// §7 브라우저: 헤더(주차 병기)·이전/다음 주·엑셀 저장 파일명.
func TestAudit227_BrowserHeaderNavExport(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	v := setup205(t)
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	v.e.Static("/static", staticDir)
	srv := httptest.NewServer(v.e)
	t.Cleanup(srv.Close)
	cmd := exec.Command("node", "95_227_header_nav_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"AUTH_COOKIE="+jwtCookieOrg(t, model.RoleOrgAdmin, "O03").Value)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}

// 95-250: 업무 회의 기본 구간은 월~일(주말 근무 포함)이고 보고서 실적 구간과 같다.
func TestAudit227_MeetingDefaultRangeIsMonToSun(t *testing.T) {
	e := echo.New()
	c := e.NewContext(httptest.NewRequest(http.MethodGet, "/meeting/board?date=2026-11-25", nil), httptest.NewRecorder())
	from, to := parseBoardRange(c)
	if from.Format("2006-01-02") != "2026-11-23" || to.Format("2006-01-02") != "2026-11-29" {
		t.Fatalf("업무 회의 기본 구간 %s ~ %s (월~일이어야 한다)", from.Format("2006-01-02"), to.Format("2006-01-02"))
	}
	// 보고서(회의일 11/30)의 실적 구간과 같다
	p := repository.ReportPeriodFor(time.Date(2026, 11, 30, 0, 0, 0, 0, time.Local), time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local))
	if p.PrevFrom != from.Format("2006-01-02") || p.PrevTo != to.Format("2006-01-02") {
		t.Fatalf("보고서 실적 %s~%s ≠ 업무 회의 %s~%s", p.PrevFrom, p.PrevTo, from.Format("2006-01-02"), to.Format("2006-01-02"))
	}
}

// 95-250: 공용 집계 — 주말 완료 업무도 두 화면에 같이 들어가고, 보고서에 사업 행이 없으면 업무 회의에 「보고서 미포함」이 표시된다.
func TestAudit227_SharedFactsWeekendAndMissingNotice(t *testing.T) {
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "audit250.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,short_name,is_active,sort_order) VALUES ('O03','O03','SI사업팀','SI',1,3)`,
		`INSERT INTO work_projects(project_id,name,status,org_id,project_kind) VALUES ('WPX','행 있는 사업','active','O03','project'),('WPY','행 없는 사업','active','O03','project')`,
		`INSERT INTO work_tasks(task_id,work_type,title,status,org_id,project_id,work_date,complete_date,assignee) VALUES
		 ('TX1','admin','평일 업무','complete','O03','WPX','2026-11-25','2026-11-25','담당'),
		 ('TX2','admin','토요일 근무','complete','O03','WPX','2026-11-28','2026-11-28','담당'),
		 ('TX3','admin','일요일 근무','complete','O03','WPX','2026-11-29','2026-11-29','담당'),
		 ('TY1','admin','행 없는 사업 업무','complete','O03','WPY','2026-11-26','2026-11-26','담당')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	restore := appclock.SetFixed(time.Date(2026, 11, 30, 8, 0, 0, 0, time.Local))
	defer restore()
	e := echo.New()
	e.Renderer = NewRenderer()
	h := New(db)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.GET("/meeting/board", h.Meeting.Board)
	if _, err := h.Stats.repo.InsertWeeklyReportRow(repository.WeeklyReportRowInput{OrgID: "O03", DisplayName: "행 있는 사업", Kind: "project", ProjectID: "WPX", Active: true}); err != nil {
		t.Fatal(err)
	}
	// 보고서 쪽 건수
	view, err := buildWeeklyReportView(h.Stats.repo, "O03", time.Date(2026, 11, 30, 0, 0, 0, 0, time.Local), false)
	if err != nil {
		t.Fatal(err)
	}
	repAdmin := 0
	for _, c := range view.Cards {
		if c.ProjectID == "WPX" {
			for _, b := range c.StatBoxes {
				if b.Key == "admin" {
					repAdmin = b.Done
				}
			}
		}
	}
	if repAdmin != 3 {
		t.Fatalf("보고서 WPX 행정 완료 %d want 3(주말 포함)", repAdmin)
	}
	// 업무 회의: 구간을 주지 않고 date 만 준다(기본 월~일)
	rr := httptest.NewRecorder()
	rq := httptest.NewRequest(http.MethodGet, "/meeting/board?date=2026-11-25&view=project", nil)
	rq.AddCookie(jwtCookieOrg(t, model.RoleOrgAdmin, "O03"))
	e.ServeHTTP(rr, rq)
	body := rr.Body.String()
	txt := strings.Join(strings.Fields(regexp.MustCompile(`(?s)<script.*?</script>|<style.*?</style>|<[^>]+>`).ReplaceAllString(body, " ")), " ")
	if !strings.Contains(txt, "행정/지원 업무 3건 · 완료 3") {
		t.Fatalf("업무 회의 WPX 행정 3/3(주말 포함)이 아니다: %.600s", txt)
	}
	if !strings.Contains(body, "data-board-facts-note") {
		t.Fatal("공용 집계 안내가 없다")
	}
	if !strings.Contains(body, "data-board-weekly-missing") || !strings.Contains(txt, "행 없는 사업") || !strings.Contains(body, "data-board-add-row") {
		t.Fatalf("보고서 미포함(사업 행 없음) 표시가 없다")
	}
	if !strings.Contains(body, "/stats/company-weekly?week=2026-11-30") {
		t.Fatal("사업 행 추가 링크가 보고서 회의일(11/30)을 가리키지 않는다")
	}
}

// 95-250: 엑셀·HWPX 제목은 실적 주차, 회의일 주차는 보조 문구로만.
func TestAudit227_ExportMeetingWeekNote(t *testing.T) {
	v := setup205(t)
	oa := jwtCookieOrg(t, model.RoleOrgAdmin, "O03")
	if note := companyWeeklyMeetingNote(repository.ReportPeriodFor(time.Date(2026, 10, 26, 0, 0, 0, 0, time.Local), time.Date(2026, 11, 20, 0, 0, 0, 0, time.Local))); note != "회의일 10월 5주차(10/26)" {
		t.Fatalf("보조 문구 %q", note)
	}
	x := v.do(t, "GET", "/stats/company-weekly/export?week=2026-10-26&org=O03&scope=team", nil, oa)
	f, err := excelize.OpenReader(bytes.NewReader(x.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sheet := f.GetSheetList()[0]
	head, _ := f.GetCellValue(sheet, "O1")
	m, _ := f.GetCellValue(sheet, "A2")
	wk, _ := f.GetCellValue(sheet, "B2")
	note, _ := f.GetCellValue(sheet, "O2")
	if head != "회의일(보조)" || note != "회의일 10월 5주차(10/26)" || m != "10" || wk != "4" {
		t.Fatalf("팀 엑셀: 월·주차는 실적(10월 4주차), 보조 열에 회의일 주차 — A2=%q B2=%q O1=%q O2=%q", m, wk, head, note)
	}
	h := v.do(t, "GET", "/stats/company-weekly/export-hwpx?week=2026-10-26&org=O03&scope=team", nil, oa)
	sec := zipSection205(t, h.Body.Bytes())
	if !strings.Contains(sec, "회의일 10월 5주차(10/26)") {
		t.Fatal("HWPX 요약에 회의일 주차 보조 문구가 없다")
	}
}
