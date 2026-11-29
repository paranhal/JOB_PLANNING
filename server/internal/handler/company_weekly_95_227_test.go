package handler

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"customer-support/internal/appclock"
	"customer-support/internal/model"
)

// 95-227: 보고서 헤더(실적 주차·회의 주차 병기, 집계 중 표시), 기본 선택 주, 미래 주 안내, 회의→보고서 링크.
func TestHTTP95_227_HeaderDefaultWeekAndFuture(t *testing.T) {
	v := setup205(t)
	oa := jwtCookieOrg(t, model.RoleOrgAdmin, "O03")
	kst := func(m, d, h int) time.Time { return time.Date(2026, time.Month(m), d, h, 0, 0, 0, model.KST()) }
	withNow := func(now time.Time) {
		restore := appclock.SetFixed(now)
		t.Cleanup(restore)
		withWeeklyNow(t, now)
	}

	// 금요일 11/27 기본 선택 = 회의일 11/30 → 실적 11/23~11/27(오늘까지), 집계 중
	withNow(kst(11, 27, 10))
	rec := v.do(t, "GET", "/stats/company-weekly?org=O03&edit=0", nil, oa)
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("%d", rec.Code)
	}
	for _, want := range []string{
		"11월 4주차(실적) · 12월 1주차(회의)",
		"실적 11.23(월)~11.27(금) · 집계 중(오늘까지) · 회의일 11/30",
		"data-weekly-clipped",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("금요일 화면에 %q 가 없다", want)
		}
	}
	// 회의 당일(월 11/30) 기본 선택도 회의일 11/30 → 전주(11/23~11/29) 실적 전체
	withNow(kst(11, 30, 9))
	body = v.do(t, "GET", "/stats/company-weekly?org=O03&edit=0", nil, oa).Body.String()
	if !strings.Contains(body, "실적 11.23(월)~11.29(일) · 회의일 11/30") || strings.Contains(body, "data-weekly-clipped") {
		t.Fatal("회의 당일은 전주 전체 실적이어야 한다")
	}
	// 시작 전 주(회의일 12/7 = 실적 11/30~12/6 을 11/27에 연다) → 집계할 데이터 없음 안내
	withNow(kst(11, 27, 10))
	body = v.do(t, "GET", "/stats/company-weekly?week=2026-12-07&org=O03&edit=0", nil, oa).Body.String()
	if !strings.Contains(body, "data-weekly-future") || !strings.Contains(body, "집계할 실적이 없습니다") {
		t.Fatal("미래 주 안내가 없다")
	}
	// 연 경계: 12/28 주(실적) → 실적 12월 5주차 · 회의 1월 1주차
	withNow(kst(12, 28, 10))
	body = v.do(t, "GET", "/stats/company-weekly?week=2026-12-28&org=O03&edit=0", nil, oa).Body.String()
	if !strings.Contains(body, "12월 4주차(실적) · 12월 5주차(회의)") {
		t.Fatalf("주차 라벨 병기 오류")
	}
}

// 95-227: 업무 회의와 보고서 건수가 다른 이유를 두 화면에 안내한다.
func TestHTTP95_227_VsNotes(t *testing.T) {
	v := setup205(t)
	oa := jwtCookieOrg(t, model.RoleOrgAdmin, "O03")
	body := v.do(t, "GET", "/stats/company-weekly?week=2026-10-26&org=O03&edit=0", nil, oa).Body.String()
	if !strings.Contains(body, "data-weekly-vs-board") || !strings.Contains(body, "/meeting/board?from=2026-10-19") || !strings.Contains(body, "to=2026-10-25") {
		t.Fatal("보고서에 업무 회의와 다른 이유 안내·링크가 없다")
	}
	if n := countCancelledBoardItems([]model.WorkListItem{{Status: "cancelled"}, {StatusLabel: "취소"}, {Status: "complete"}}); n != 2 {
		t.Fatalf("취소 건수 %d want 2", n)
	}
}

// 95-227: 「사업 미매칭」 업무를 주간 보고서에서 바로 사업 연결할 수 있고, 연결하면 미매칭 표시가 사라진다.
func TestHTTP95_227_MatchPendingLinkFromWeekly(t *testing.T) {
	v := setup205(t)
	if _, err := v.db.Exec(`INSERT INTO work_tasks(task_id,work_type,title,status,org_id,work_date,complete_date,project_match_pending)
		VALUES ('MP1','support','KDI 테스트','complete','O03','2026-10-21','2026-10-21',1)`); err != nil {
		t.Fatal(err)
	}
	oa := jwtCookieOrg(t, model.RoleOrgAdmin, "O03")
	body := v.do(t, "GET", w205+"&edit=0", nil, oa).Body.String()
	i := strings.Index(body, "data-weekly-match-pending")
	if i < 0 {
		t.Fatal("사업 미매칭 목록이 없다")
	}
	seg := body[i:]
	if j := strings.Index(seg, "data-weekly-row"); j < 0 || !strings.Contains(seg[:j+1800], "data-weekly-link") || !strings.Contains(seg, "MP1") {
		t.Fatal("미매칭 항목에 「사업 연결」 버튼이 없다")
	}
	if !strings.Contains(body, "weekly_link_modal") && !strings.Contains(body, "data-weekly-link-modal") && !strings.Contains(body, "weekly-link.js") {
		t.Fatal("사업 연결 창·스크립트가 없다")
	}
	// 연결하면 pending 이 꺼진다
	if _, _, err := v.h.Stats.wbRepo.SetTaskProject("O03", "MP1", "WP-A"); err != nil {
		t.Fatal(err)
	}
	var pending int
	_ = v.db.QueryRow(`SELECT COALESCE(project_match_pending,0) FROM work_tasks WHERE task_id='MP1'`).Scan(&pending)
	if pending != 0 {
		t.Fatalf("사업을 연결했는데 미매칭 표시가 남았다 %d", pending)
	}
}

// 보고서 줄(전주 추진내역·차주 추진계획)과 「연결된 업무」에서 원본으로 들어가는 링크가 있다.
func TestHTTP95_227_LineAndLinkedOpenLinks(t *testing.T) {
	v := setup205(t)
	oa := jwtCookieOrg(t, model.RoleOrgAdmin, "O03")
	body := v.do(t, "GET", w205+"&edit=0", nil, oa).Body.String()
	if !strings.Contains(body, "data-weekly-line-link") || !strings.Contains(body, `href="/workboard/tasks/`) {
		t.Fatal("보고서 줄에 업무로 가는 링크가 없다")
	}
	if !strings.Contains(body, "data-weekly-linked-open") {
		t.Fatal("연결된 업무에 열기 링크가 없다")
	}
}

// 95-246: KPI 박스를 누르면 데이터가 잡힌 사업 목록이 펼쳐지고, 눌러서 사업 화면(또는 이 화면의 카드)으로 들어간다.
func TestHTTP95_246_KPIBoxListsProjects(t *testing.T) {
	v := setup205(t)
	oa := jwtCookieOrg(t, model.RoleOrgAdmin, "O03")
	body := v.do(t, "GET", w205+"&edit=0", nil, oa).Body.String()
	for _, want := range []string{"data-weekly-kpi-toggle", "data-weekly-kpi-modal", "data-weekly-kpi-project", "data-weekly-kpi-sub", "data-weekly-kpi-table", `href="/projects/WP-A"`, `id="wc-`} {
		if !strings.Contains(body, want) {
			t.Fatalf("KPI 박스 목록에 %q 가 없다", want)
		}
	}
	view := v.view205(t)
	var proj, act *weeklyKPIItem
	for _, k := range view.KPI {
		if k.Label == "사업 업무" && len(k.Items) > 0 {
			proj = &k.Items[0]
		}
		if k.Label == "영업·지원" && len(k.Items) > 0 {
			act = &k.Items[0]
		}
	}
	if proj == nil || proj.Name != "충남도서관" || proj.Href != "/projects/WP-A" || proj.Count < 1 {
		t.Fatalf("사업 업무 목록 %+v", proj)
	}
	if act == nil || !strings.HasPrefix(act.Href, "#wc-") {
		t.Fatalf("영업·지원 목록은 이 화면의 카드로 이동해야 한다 %+v", act)
	}
}

// 95-246: KPI 목록의 사업을 누르면 그 사업의 개별 작업이 펼쳐지고 각 작업으로 들어갈 수 있다.
func TestHTTP95_246_KPIItemRowsLinkToWork(t *testing.T) {
	v := setup205(t)
	oa := jwtCookieOrg(t, model.RoleOrgAdmin, "O03")
	body := v.do(t, "GET", w205+"&edit=0", nil, oa).Body.String()
	if !strings.Contains(body, "data-weekly-kpi-rows") || !strings.Contains(body, "data-weekly-kpi-row-link") {
		t.Fatal("팝업 표에 개별 작업 줄·링크가 없다")
	}
	if strings.Contains(body, "data-weekly-kpi-item-toggle") {
		t.Fatal("박스 안쪽 펼침이 남아 있다(팝업으로 바꿨다)")
	}
	view := v.view205(t)
	found := false
	for _, k := range view.KPI {
		if k.Label != "사업 업무" {
			continue
		}
		for _, it := range k.Items {
			for _, r := range it.Rows {
				if strings.HasPrefix(r.Href, "/workboard/tasks/") && r.Title != "" {
					found = true
				}
			}
			if it.HrefLabel != "사업 화면" {
				t.Fatalf("사업 화면 이동 버튼 이름 %q", it.HrefLabel)
			}
		}
	}
	if !found {
		t.Fatal("개별 업무 줄에 업무로 가는 링크가 없다")
	}
}
