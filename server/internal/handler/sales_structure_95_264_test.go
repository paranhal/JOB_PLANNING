package handler

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
)

// 95-264 1단계: 영업 수행 구조 탭·단계/하부 업무 CRUD·직접 완료·보류·복사·권한.

func planPost(t *testing.T, e *echo.Echo, path string, form url.Values, ck *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://localhost"+path, strings.NewReader(form.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	if ck == nil {
		ck = jwtCookie(t)
	}
	req.AddCookie(ck)
	e.ServeHTTP(rec, req)
	return rec
}

func newPlanSales264(t *testing.T) (*echo.Echo, *sql.DB, string) {
	t.Helper()
	e, db := newSalesServerDB(t)
	rec := doForm(t, e, "/sales", url.Values{"name": {"윈세프 영업"}})
	id := salesIDFromRedirect(t, rec.Header().Get("Location"))
	return e, db, id
}

func oneVal(t *testing.T, db *sql.DB, q string, args ...interface{}) string {
	t.Helper()
	var s string
	if err := db.QueryRow(q, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return s
}

func planPhaseID(t *testing.T, db *sql.DB, name string) string {
	return oneVal(t, db, `SELECT phase_id FROM sales_phases WHERE name=?`, name)
}

func planPkgID(t *testing.T, db *sql.DB, name string) string {
	return oneVal(t, db, `SELECT package_id FROM sales_packages WHERE name=? ORDER BY created_at DESC LIMIT 1`, name)
}

func TestSalesPlanTabHiddenSummaryWithoutPhases264(t *testing.T) {
	e, _, id := newPlanSales264(t)
	body := doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	if !strings.Contains(body, "data-sales-plan") || !strings.Contains(body, "data-plan-empty") {
		t.Fatal("수행 구조 탭 또는 빈 상태 안내가 없다")
	}
	if strings.Contains(body, "data-plan-summary") {
		t.Fatal("단계가 없는데 요약이 보인다")
	}
	// 기존 탭·단계 진행(발굴·제안·입찰)은 그대로
	for _, w := range []string{"활동 로그", "관계자"} {
		if !strings.Contains(body, w) {
			t.Fatalf("기존 탭 %s 사라짐", w)
		}
	}
}

func TestSalesPlanCRUDAndStates264(t *testing.T) {
	e, db, id := newPlanSales264(t)
	if rec := planPost(t, e, "/sales/"+id+"/phases", url.Values{"name": {"현황 파악"}}, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("단계 추가 %d", rec.Code)
	}
	ph := planPhaseID(t, db, "현황 파악")
	planPost(t, e, "/sales/"+id+"/packages", url.Values{"phase_id": {ph}, "name": {"담당자 면담"}, "due_date": {"2020-01-01"}}, nil)
	planPost(t, e, "/sales/"+id+"/packages", url.Values{"phase_id": {ph}, "name": {"현행 시스템 조사"}, "due_date": {"2099-01-01"}}, nil)
	k1, k2 := planPkgID(t, db, "담당자 면담"), planPkgID(t, db, "현행 시스템 조사")
	if owner := oneVal(t, db, `SELECT assignee_uid FROM sales_packages WHERE package_id=?`, k1); owner == "" {
		t.Log("담당자 기본값이 비어 있음(영업 담당자가 없는 건)")
	}

	body := doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	for _, w := range []string{"data-plan-summary", "수행 진행 0%", "단계 0/1", "지연 1건", "data-pkg-late-badge", "담당자 면담", "현행 시스템 조사"} {
		if !strings.Contains(body, w) {
			t.Fatalf("목록에 %q 없음", w)
		}
	}

	// 직접 완료 → 100%, 지연 해제, 새로고침 후 유지
	planPost(t, e, "/sales/"+id+"/packages/"+k1+"/done", url.Values{"on": {"1"}}, nil)
	if st := oneVal(t, db, `SELECT status FROM sales_packages WHERE package_id=?`, k1); st != "done" {
		t.Fatalf("완료 저장 안 됨 %s", st)
	}
	if oneVal(t, db, `SELECT done_date FROM sales_packages WHERE package_id=?`, k1) == "" {
		t.Fatal("완료일이 비었다")
	}
	body = doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	if !strings.Contains(body, "수행 진행 50%") || !strings.Contains(body, "지연 0건") {
		t.Fatalf("완료 후 요약이 맞지 않다")
	}
	// 완료 취소
	planPost(t, e, "/sales/"+id+"/packages/"+k1+"/done", url.Values{"on": {"0"}}, nil)
	if st := oneVal(t, db, `SELECT status FROM sales_packages WHERE package_id=?`, k1); st != "auto" {
		t.Fatalf("완료 취소 %s", st)
	}
	// 보류 → 지연 제외, 해제
	planPost(t, e, "/sales/"+id+"/packages/"+k1+"/hold", url.Values{"on": {"1"}}, nil)
	body = doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	if !strings.Contains(body, "지연 0건") || strings.Contains(body, "data-pkg-late-badge") {
		t.Fatal("보류인데 지연으로 남는다")
	}
	planPost(t, e, "/sales/"+id+"/packages/"+k1+"/hold", url.Values{"on": {"0"}}, nil)
	if st := oneVal(t, db, `SELECT status FROM sales_packages WHERE package_id=?`, k1); st != "auto" {
		t.Fatalf("보류 해제 %s", st)
	}

	// 이동·수정
	planPost(t, e, "/sales/"+id+"/packages/"+k2+"/move", url.Values{"dir": {"up"}}, nil)
	if first := oneVal(t, db, `SELECT name FROM sales_packages WHERE phase_id=? ORDER BY sort_order LIMIT 1`, ph); first != "현행 시스템 조사" {
		t.Fatalf("이동 후 첫 항목 %s", first)
	}
	planPost(t, e, "/sales/"+id+"/packages/"+k2, url.Values{"name": {"현행 조사(수정)"}, "due_date": {"2099-02-01"}, "track_mode": {"task"}, "weight": {"3"}}, nil)
	if oneVal(t, db, `SELECT name||weight FROM sales_packages WHERE package_id=?`, k2) != "현행 조사(수정)3" {
		t.Fatal("하부 업무 수정이 저장되지 않았다")
	}
	planPost(t, e, "/sales/"+id+"/phases/"+ph, url.Values{"name": {"현황 파악 v2"}, "plan_start": {"2026-12-01"}, "plan_end": {"2026-12-20"}, "weight": {"2"}}, nil)
	if oneVal(t, db, `SELECT name||plan_end FROM sales_phases WHERE phase_id=?`, ph) != "현황 파악 v22026-12-20" {
		t.Fatal("단계 수정이 저장되지 않았다")
	}
	// 날짜 역전은 거부(저장 안 됨)
	rec := planPost(t, e, "/sales/"+id+"/phases/"+ph, url.Values{"name": {"역전"}, "plan_start": {"2026-12-20"}, "plan_end": {"2026-12-01"}}, nil)
	if !strings.Contains(rec.Header().Get("Location"), "plan_warn") || oneVal(t, db, `SELECT name FROM sales_phases WHERE phase_id=?`, ph) != "현황 파악 v2" {
		t.Fatal("날짜 역전이 저장됐다")
	}
}

func TestSalesPlanCopyPhaseResetsState264(t *testing.T) {
	e, db, id := newPlanSales264(t)
	planPost(t, e, "/sales/"+id+"/phases", url.Values{"name": {"제안"}}, nil)
	ph := planPhaseID(t, db, "제안")
	planPost(t, e, "/sales/"+id+"/packages", url.Values{"phase_id": {ph}, "name": {"제안서 작성"}, "due_date": {"2026-12-12"}}, nil)
	k := planPkgID(t, db, "제안서 작성")
	planPost(t, e, "/sales/"+id+"/packages/"+k+"/done", url.Values{"on": {"1"}}, nil)
	// 활동 연결(3단계 이전이라 SQL 로 직접)
	if _, err := db.Exec(`INSERT INTO sales_activities(activity_id, sales_id, activity_date, activity_type, package_id) VALUES('SA-264-1',?, '2026-12-01','call',?)`, id, k); err != nil {
		t.Fatal(err)
	}
	planPost(t, e, "/sales/"+id+"/phases/"+ph+"/copy", url.Values{}, nil)
	cp := planPhaseID(t, db, "제안 (복사)")
	if n := oneVal(t, db, `SELECT COUNT(*) FROM sales_packages WHERE phase_id=?`, cp); n != "1" {
		t.Fatalf("복사된 하부 업무 %s건", n)
	}
	if st := oneVal(t, db, `SELECT status||done_date FROM sales_packages WHERE phase_id=?`, cp); st != "auto" {
		t.Fatalf("복사본 상태 초기화 안 됨 %q", st)
	}
	if n := oneVal(t, db, `SELECT COUNT(*) FROM sales_activities WHERE package_id IN (SELECT package_id FROM sales_packages WHERE phase_id=?)`, cp); n != "0" {
		t.Fatal("활동 연결이 복사됐다")
	}
	if due := oneVal(t, db, `SELECT due_date FROM sales_packages WHERE phase_id=?`, cp); due != "2026-12-12" {
		t.Fatalf("기한 복사 %s", due)
	}
	// 원본은 그대로(완료 유지)
	if st := oneVal(t, db, `SELECT status FROM sales_packages WHERE package_id=?`, k); st != "done" {
		t.Fatal("원본이 바뀌었다")
	}
}

func TestSalesPlanDeleteRules264(t *testing.T) {
	e, db, id := newPlanSales264(t)
	planPost(t, e, "/sales/"+id+"/phases", url.Values{"name": {"시연"}}, nil)
	ph := planPhaseID(t, db, "시연")
	planPost(t, e, "/sales/"+id+"/packages", url.Values{"phase_id": {ph}, "name": {"현장 시연"}}, nil)
	k := planPkgID(t, db, "현장 시연")
	if _, err := db.Exec(`INSERT INTO sales_activities(activity_id, sales_id, activity_date, activity_type, package_id) VALUES('SA-264-2',?, '2026-12-01','visit',?)`, id, k); err != nil {
		t.Fatal(err)
	}
	// 연결 활동이 있으면 하부 업무·단계 삭제 거부
	rec := planPost(t, e, "/sales/"+id+"/packages/"+k+"/delete", url.Values{}, nil)
	if !strings.Contains(rec.Header().Get("Location"), "plan_warn") || oneVal(t, db, `SELECT COUNT(*) FROM sales_packages WHERE package_id=?`, k) != "1" {
		t.Fatal("활동이 있는 하부 업무가 삭제됐다")
	}
	if msg, _ := url.QueryUnescape(rec.Header().Get("Location")); !strings.Contains(msg, "보류로 바꾸세요") {
		t.Fatalf("안내 문구 %s", msg)
	}
	rec = planPost(t, e, "/sales/"+id+"/phases/"+ph+"/delete", url.Values{}, nil)
	if oneVal(t, db, `SELECT COUNT(*) FROM sales_phases WHERE phase_id=?`, ph) != "1" {
		t.Fatal("활동이 있는 하부 업무를 품은 단계가 삭제됐다")
	}
	// 보류는 허용
	planPost(t, e, "/sales/"+id+"/packages/"+k+"/hold", url.Values{"on": {"1"}}, nil)
	if oneVal(t, db, `SELECT status FROM sales_packages WHERE package_id=?`, k) != "hold" {
		t.Fatal("보류가 안 된다")
	}
	// 활동 없는 하부 업무·단계는 삭제(하위 포함)
	if _, err := db.Exec(`DELETE FROM sales_activities WHERE activity_id='SA-264-2'`); err != nil {
		t.Fatal(err)
	}
	planPost(t, e, "/sales/"+id+"/phases/"+ph+"/delete", url.Values{}, nil)
	if oneVal(t, db, `SELECT COUNT(*) FROM sales_phases`) != "0" || oneVal(t, db, `SELECT COUNT(*) FROM sales_packages`) != "0" {
		t.Fatal("단계 삭제 시 하위가 남았다")
	}
}

func TestSalesPlanPermissionsAndClosed264(t *testing.T) {
	e, db, id := newPlanSales264(t)
	planPost(t, e, "/sales/"+id+"/phases", url.Values{"name": {"권한 단계"}}, nil)
	ph := planPhaseID(t, db, "권한 단계")
	for _, ck := range []*http.Cookie{jwtCookieReadOnly(t, "sales"), jwtCookieRole(t, "observer")} {
		for _, path := range []string{"/sales/" + id + "/phases", "/sales/" + id + "/phases/" + ph, "/sales/" + id + "/phases/" + ph + "/delete", "/sales/" + id + "/packages"} {
			rec := planPost(t, e, path, url.Values{"name": {"x"}, "phase_id": {ph}}, ck)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s: %d (403 기대)", path, rec.Code)
			}
		}
		// 열람은 가능하고 쓰기 버튼은 숨겨진다
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "http://localhost/sales/"+id+"?tab=plan", nil)
		req.AddCookie(ck)
		e.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK && (strings.Contains(rec.Body.String(), "data-phase-create") || strings.Contains(rec.Body.String(), "data-pkg-create")) {
			t.Fatal("쓰기 권한이 없는데 추가 폼이 보인다")
		}
	}
	if oneVal(t, db, `SELECT COUNT(*) FROM sales_phases`) != "1" {
		t.Fatal("권한 없는 요청이 데이터를 바꿨다")
	}
	// 종료 영업 건: 쓰기 거부, 읽기 전용 표시
	if _, err := db.Exec(`UPDATE sales_projects SET stage='closed' WHERE sales_id=?`, id); err != nil {
		t.Fatal(err)
	}
	if rec := planPost(t, e, "/sales/"+id+"/phases", url.Values{"name": {"종료 후"}}, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("종료 건 쓰기 %d", rec.Code)
	}
	body := doGet(t, e, "/sales/"+id+"?tab=plan").Body.String()
	if strings.Contains(body, "data-phase-create") || !strings.Contains(body, "data-plan-closed") {
		t.Fatal("종료 건은 읽기 전용이어야 한다")
	}
}

func TestSalesPlanOtherSalesIDsRejected264(t *testing.T) {
	e, db, id := newPlanSales264(t)
	rec2 := doForm(t, e, "/sales", url.Values{"name": {"다른 영업"}})
	other := salesIDFromRedirect(t, rec2.Header().Get("Location"))
	planPost(t, e, "/sales/"+other+"/phases", url.Values{"name": {"남의 단계"}}, nil)
	oph := planPhaseID(t, db, "남의 단계")
	planPost(t, e, "/sales/"+other+"/packages", url.Values{"phase_id": {oph}, "name": {"남의 업무"}}, nil)
	ok := planPkgID(t, db, "남의 업무")
	// 다른 영업 건 경로로는 수정·삭제할 수 없다
	planPost(t, e, "/sales/"+id+"/phases/"+oph+"/delete", url.Values{}, nil)
	planPost(t, e, "/sales/"+id+"/packages/"+ok+"/delete", url.Values{}, nil)
	planPost(t, e, "/sales/"+id+"/packages", url.Values{"phase_id": {oph}, "name": {"끼워넣기"}}, nil)
	if oneVal(t, db, `SELECT COUNT(*) FROM sales_phases WHERE phase_id=?`, oph) != "1" || oneVal(t, db, `SELECT COUNT(*) FROM sales_packages WHERE phase_id=?`, oph) != "1" {
		t.Fatal("다른 영업 건의 구조가 바뀌었다")
	}
}

func TestSalesPlanSummaryOnListOnlyWithPhases264(t *testing.T) {
	e, db, id := newPlanSales264(t)
	e2 := doForm(t, e, "/sales", url.Values{"name": {"단계 없는 영업"}})
	_ = e2
	list := doGet(t, e, "/sales?display=list").Body.String()
	if strings.Contains(list, "data-plan-progress") {
		t.Fatal("단계가 없는 건에 수행 진행이 보인다")
	}
	planPost(t, e, "/sales/"+id+"/phases", url.Values{"name": {"목록 표시"}}, nil)
	ph := planPhaseID(t, db, "목록 표시")
	planPost(t, e, "/sales/"+id+"/packages", url.Values{"phase_id": {ph}, "name": {"업무"}, "due_date": {"2020-01-01"}}, nil)
	list = doGet(t, e, "/sales?display=list").Body.String()
	if strings.Count(list, "data-plan-progress") != 1 {
		t.Fatalf("단계가 있는 1건만 수행 진행이 보여야 한다: %d", strings.Count(list, "data-plan-progress"))
	}
	pipe := doGet(t, e, "/sales/pipeline").Body.String()
	_ = pipe
}

func TestSalesPlanBrowser264(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	e, _, id := newPlanSales264(t)
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-264"))
	_ = os.MkdirAll(shot, 0o755)
	cmd := exec.Command("node", "95_264_sales_plan_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"ADMIN_COOKIE="+jwtCookie(t).Value, "SCREENSHOT_DIR="+shot, "SALES_ID="+id)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}
