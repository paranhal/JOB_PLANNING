package handler

import (
	"database/sql"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-268: 사업 카드 팝업의 건수는 항상 행 수와 같고, 통계 박스가 비어도 보고서 줄에서 행이 만들어져 업무 상세로 연결된다.
func setup268(t *testing.T) (*echoHandler268, string) {
	t.Helper()
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "cw268.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ex := func(q string, a ...interface{}) {
		if _, err := db.Exec(q, a...); err != nil {
			t.Fatal(err)
		}
	}
	ex(`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,short_name,is_active,sort_order) VALUES('O02','O02','미디어사업팀','미디어',1,9)`)
	ex(`INSERT INTO work_projects(project_id,name,status,org_id) VALUES
		('P-CARRY','이월만있는사업','active','O02'),('P-DONE','전주완료사업','active','O02'),('P-EMPTY','아무것도없는사업','active','O02')`)
	// 실적 주 2026-08-10~16, 차주 계획 08-17~. 이월 = 8주 전 예정인 미완 업무.
	ex(`INSERT INTO work_tasks(task_id,work_type,title,status,project_id,org_id,complete_date,work_date,due_date,assignee) VALUES
		('T-CARRY','project_work','이월지연작업','waiting','P-CARRY','O02',NULL,'2026-06-22','2026-06-22','미디어담당'),
		('T-DONE','project_work','전주완료작업','complete','P-DONE','O02','2026-08-12','2026-08-12','2026-08-12','미디어담당')`)
	ex(`INSERT INTO weekly_report_rows(row_key,sheet_row,display_name,row_kind,project_id,org_id,activity_kind,is_active,sort_order) VALUES
		('WR-C',20,'이월만있는사업','project','P-CARRY','O02','',1,0),
		('WR-D',21,'전주완료사업','project','P-DONE','O02','',1,1),
		('WR-E',22,'아무것도없는사업','project','P-EMPTY','O02','',1,2)`)
	e, h := setup268Server(t, db)
	return &echoHandler268{e: e, h: h}, "/stats/company-weekly?week=2026-08-17&org=O02"
}

func TestHTTP95_268_PopupCountEqualsRows(t *testing.T) {
	s, path := setup268(t)
	body := do266(t, s.e, "GET", path, nil, jwtCookieOrg(t, model.RoleOrgAdmin, "O02")).Body.String()

	// 사업 팝업(2단계)별로 「N건」과 행 수를 비교한다.
	nameRe := regexp.MustCompile(`<h3 class="text-lg font-bold text-ink">([^<]+?) <span[^>]*>(\d+)건</span></h3>`)
	found := map[string][3]interface{}{}
	for _, sec := range strings.Split(body, "data-weekly-kpi-sub")[1:] {
		if end := strings.Index(sec, "</tbody>"); end >= 0 {
			sec = sec[:end]
		}
		m := nameRe.FindStringSubmatch(sec)
		if m == nil {
			continue
		}
		rows := strings.Count(sec, `<td class="px-3 py-2 text-ink-muted">`)
		found[strings.TrimSpace(m[1])] = [3]interface{}{m[2], rows, sec}
	}
	for _, name := range []string{"이월만있는사업", "전주완료사업"} {
		f, ok := found[name]
		if !ok {
			t.Fatalf("%s 팝업을 찾지 못했다: %v", name, keys268(found))
		}
		if f[0].(string) != itoa268(f[1].(int)) {
			t.Fatalf("%s: 건수 %s ≠ 행 수 %d", name, f[0], f[1])
		}
		if f[1].(int) < 1 {
			t.Fatalf("%s: 행이 없다", name)
		}
	}
	// 이월만 있는 사업: 줄에서 행이 생기고 업무 상세로 연결되며 이월 배지가 붙는다.
	carry := found["이월만있는사업"][2].(string)
	if !strings.Contains(carry, "이월지연작업") || !strings.Contains(carry, `href="/workboard/tasks/T-CARRY`) && !strings.Contains(carry, "T-CARRY") {
		t.Fatalf("이월 행/링크가 없다: %s", carry)
	}
	if !strings.Contains(carry, "이월 지연") || !strings.Contains(body, "data-weekly-kpi-carry") {
		t.Fatal("이월 배지·칩이 없다")
	}
	// 전주 완료 사업: 박스(완료) 행 1건, 이월 칩 없음.
	if !strings.Contains(found["전주완료사업"][2].(string), "전주완료작업") {
		t.Fatal("전주 완료 업무 행이 없다")
	}
	// 줄도 박스도 없는 사업은 사업 업무 KPI 목록에 나오지 않는다(건수 0 팝업 없음).
	if _, ok := found["아무것도없는사업"]; ok {
		t.Fatal("내용 없는 사업이 사업 업무 목록에 나온다")
	}
}

func TestIsCarryLineText268(t *testing.T) {
	for in, want := range map[string]bool{
		"BRT 배관(6주 지연) 1회(이월)": true, "작업(2주 지연)": true, "일반 업무": false, "(기관용) 점검": false,
	} {
		if isCarryLineText(in) != want {
			t.Fatalf("%q → %v", in, !want)
		}
	}
}

func TestLineRowsCountMatches268(t *testing.T) {
	done := []repository.CompanyWeeklyLine{{Text: "완료줄", Key: "task:T1"}, {Text: "  "}}
	plan := []repository.CompanyWeeklyLine{{Text: "계획줄(3주 지연) 1회(이월)", Key: "task:T2"}, {Text: "자유 입력 줄"}}
	rows := lineRows(done, "전주 추진", plan, "차주 계획")
	if len(rows) != 3 {
		t.Fatalf("빈 줄은 빼고 3행이어야 한다: %d", len(rows))
	}
	if rows[0].Href != "key:task:T1" || rows[0].Status != "전주 추진" || !rows[1].Carry || rows[1].Status != "이월 지연" || rows[2].Carry {
		t.Fatalf("행 속성이 틀렸다: %+v", rows)
	}
}

type echoHandler268 struct {
	e *echo.Echo
	h *Handler
}

func setup268Server(t *testing.T, db *sql.DB) (*echo.Echo, *Handler) {
	t.Helper()
	e := echo.New()
	e.Renderer = NewRenderer()
	h := New(db)
	mountWeeklyUI(e, h)
	return e, h
}

func itoa268(n int) string { return strconv.Itoa(n) }

func keys268(m map[string][3]interface{}) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestWeeklyPopupBrowser268(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	s, _ := setup268(t)
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	s.e.Static("/static", staticDir)
	srv := httptest.NewServer(s.e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-268"))
	_ = os.MkdirAll(shot, 0o755)
	cmd := exec.Command("node", "95_268_weekly_popup_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"ORG_COOKIE="+jwtCookieOrg(t, model.RoleOrgAdmin, "O02").Value, "SCREENSHOT_DIR="+shot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		o := string(out)
		if strings.Contains(o, "Executable doesn't exist") || strings.Contains(o, "browserType.launch") {
			t.Skip(o)
		}
		t.Fatalf("browser: %v\n%s", err, o)
	}
}
