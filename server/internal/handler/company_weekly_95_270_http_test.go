package handler

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/xuri/excelize/v2"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

const w270 = "/stats/company-weekly?week=2026-08-17&org="

// 95-270: PPT 의 4개 팀(경영지원·사업관리·미디어·SI) 사례를 본뜬 자료로, 행이 없어도 입력 업무가 보고서(화면·엑셀·HWPX)에 자동 반영된다.
func setup270HTTP(t *testing.T) (*echo.Echo, *Handler) {
	t.Helper()
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "cw270h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ex := func(q string, a ...interface{}) {
		t.Helper()
		if _, err := db.Exec(q, a...); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	for _, o := range [][2]string{{"O02", "미디어사업팀"}, {"O03", "SI사업팀"}, {"O04", "경영지원팀"}, {"O05", "사업관리팀"}} {
		ex(`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,short_name,is_active,sort_order) VALUES(?,?,?,?,1,9)`, o[0], o[0], o[1], o[1])
	}
	ex(`INSERT INTO work_projects(project_id,name,status,org_id) VALUES
		('P-MD1','제민천 산책로 자동화사업','active','O02'),('P-MD2','공주시 제민천 산책로 자동화사업(2차)','active','O02'),
		('P-SI','스쿨넷 5단계 사업','active','O03')`)
	ex(`INSERT INTO weekly_report_rows(row_key,sheet_row,display_name,row_kind,project_id,org_id,activity_kind,is_active,sort_order) VALUES
		('WR-MD1',20,'제민천 산책로 자동화사업','project','P-MD1','O02','',1,0),('WR-SI',20,'스쿨넷 5단계 사업','project','P-SI','O03','',1,0)`)
	ex(`INSERT INTO work_tasks(task_id,work_type,title,description,status,project_id,org_id,complete_date,work_date,due_date,assignee,category_code) VALUES
		('E1','admin','경영지원 업무','- 이카운트 회계전표 및 일일업무','complete',NULL,'O04','2026-08-10','2026-08-10','2026-08-10','김장훈','mgmt'),
		('E2','admin','경영지원 업무','1. 자금결제요청서 작성','complete',NULL,'O04','2026-08-11','2026-08-11','2026-08-11','모은정','mgmt'),
		('E3','admin','경영지원 업무','2. 가결산 자료','complete',NULL,'O04','2026-08-12','2026-08-12','2026-08-12','모은정','mgmt'),
		('B1','support','목조문화유산 통신 정기점검서 제출','12월 정기점검서 및 청구서류','complete','P-MD1','O05','2026-08-11','2026-08-11','2026-08-11','박노선',NULL),
		('B2','admin','청년공유주택 CCTV 착공서류','착공서류 작성 및 제출','complete',NULL,'O05','2026-08-11','2026-08-11','2026-08-11','박노선',NULL),
		('M1','project_work','제민천 2차 게이트 설치','게이트 설치 및 시험','complete','P-MD2','O02','2026-08-12','2026-08-12','2026-08-12','박진규',NULL),
		('M2','project_work','공주시청관제센터 정기점검 보고서','보고서 작성','complete',NULL,'O02','2026-08-12','2026-08-12','2026-08-12','김순규',NULL),
		('S1','admin','스쿨넷 현황조사','전산실 현황조사','complete','P-SI','O03','2026-08-12','2026-08-12','2026-08-12','박성준',NULL)`)
	e := echo.New()
	e.Renderer = NewRenderer()
	h := New(db)
	mountWeeklyUI(e, h)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.GET("/stats/company-weekly/export-hwpx", h.Stats.ExportWeeklyReportSummary)
	return e, h
}

func TestHTTP95_270_FourTeamsAutoReflect(t *testing.T) {
	e, _ := setup270HTTP(t)
	cases := []struct {
		org   string
		wants []string
	}{
		{"O04", []string{"경영지원 업무 — 이카운트 회계전표 및 일일업무", "경영지원 업무 — 자금결제요청서 작성", "경영지원 업무 — 가결산 자료"}},
		{"O05", []string{"목조문화유산 통신 정기점검서 제출 — 12월 정기점검서 및 청구서류", "청년공유주택 CCTV 착공서류 — 착공서류 작성 및 제출", "제민천 산책로 자동화사업"}},
		{"O02", []string{"제민천 2차 게이트 설치 — 게이트 설치 및 시험", "공주시청관제센터 정기점검 보고서 — 보고서 작성", "공주시 제민천 산책로 자동화사업(2차)"}},
		{"O03", []string{"스쿨넷 현황조사 — 전산실 현황조사"}},
	}
	for _, c := range cases {
		ck := jwtCookieOrg(t, model.RoleOrgAdmin, c.org)
		rec := do266(t, e, "GET", w270+c.org, nil, ck)
		body := rec.Body.String()
		if rec.Code != 200 {
			t.Fatalf("%s 화면 %d", c.org, rec.Code)
		}
		for _, w := range c.wants {
			if !strings.Contains(body, w) {
				t.Fatalf("%s 화면에 %q 없음", c.org, w)
			}
		}
		if strings.Contains(body, "보고서에 포함되지 않은 활동") {
			t.Fatalf("%s: 자동 반영 뒤에도 「포함되지 않은 활동」이 남았다", c.org)
		}
		// 엑셀: 화면과 같은 줄
		x := do266(t, e, "GET", "/stats/company-weekly/export?week=2026-08-17&org="+c.org+"&scope=team", nil, ck)
		f, err := excelize.OpenReader(bytes.NewReader(x.Body.Bytes()))
		if err != nil {
			t.Fatalf("%s 엑셀: %v", c.org, err)
		}
		all := ""
		for _, sh := range f.GetSheetList() {
			rows, _ := f.GetRows(sh)
			for _, row := range rows {
				all += strings.Join(row, "|")
			}
		}
		// HWPX
		h := do266(t, e, "GET", "/stats/company-weekly/export-hwpx?week=2026-08-17&org="+c.org+"&scope=team", nil, ck)
		if h.Code != http.StatusOK {
			t.Fatalf("%s HWPX %d", c.org, h.Code)
		}
		zr, err := zip.NewReader(bytes.NewReader(h.Body.Bytes()), int64(h.Body.Len()))
		if err != nil {
			t.Fatal(err)
		}
		sec := ""
		for _, zf := range zr.File {
			if zf.Name == "Contents/section0.xml" {
				rc, _ := zf.Open()
				b, _ := io.ReadAll(rc)
				rc.Close()
				sec = string(b)
			}
		}
		key := c.wants[0]
		if i := strings.Index(key, " — "); i > 0 {
			key = key[:i] // 줄 문구 앞부분(업무명)은 엑셀·HWPX 에도 있어야 한다
		}
		if !strings.Contains(all, key) || !strings.Contains(sec, key) {
			t.Fatalf("%s 엑셀=%v HWPX=%v 에 %q 없음", c.org, strings.Contains(all, key), strings.Contains(sec, key), key)
		}
	}
	// 사업관리팀 확정: 가상 행이 실제 행으로 저장되고 재확정해도 중복 없음
	ck := jwtCookieOrg(t, model.RoleOrgAdmin, "O05")
	beforeN := strings.Count(do266(t, e, "GET", w270+"O05", nil, ck).Body.String(), "청년공유주택 CCTV 착공서류 — 착공서류 작성 및 제출")
	if beforeN == 0 {
		t.Fatal("확정 전 줄이 없다")
	}
	for i := 0; i < 2; i++ {
		if r := do266(t, e, "POST", "/stats/company-weekly/ui-confirm", map[string][]string{"week": {"2026-08-17"}, "org": {"O05"}}, ck); r.Code != http.StatusSeeOther {
			t.Fatalf("확정 %d", r.Code)
		}
	}
	body := do266(t, e, "GET", w270+"O05", nil, ck).Body.String()
	if n := strings.Count(body, "청년공유주택 CCTV 착공서류 — 착공서류 작성 및 제출"); n != beforeN {
		t.Fatalf("확정 뒤 줄 수가 달라졌다(중복·유실) %d → %d", beforeN, n)
	}
}
