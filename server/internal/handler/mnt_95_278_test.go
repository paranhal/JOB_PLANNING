package handler

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"customer-support/internal/model"
)

// 95-278: 정기점검 캘린더 「연차 보기」 체크박스.

func mnt278Page(t *testing.T, e interface {
	ServeHTTP(http.ResponseWriter, *http.Request)
}, planID, month string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/maintenance/"+planID+"?view=calendar&month="+month, nil)
	req.AddCookie(jwtCookie(t))
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %d", rec.Code)
	}
	return rec.Body.String()
}

func Test95_278_ServerRenderLeaveToggle(t *testing.T) {
	e, db, mnt, p := newMnt95107App(t)
	insert105Visit(t, mnt, model.MaintenanceVisit{
		PlanID: p.PlanID, VisitDate: "2026-08-12", CustomerID: "c107a", ProductType: "KLAS", Assignee: "최혜영", ShortName: "해미",
	})
	if _, err := db.Exec(`INSERT INTO staff_leaves(leave_id,user_id,leave_date,leave_kind) VALUES ('sl278','admin-id','2026-08-12','annual')`); err != nil {
		t.Fatal(err)
	}
	out := mnt278Page(t, e, p.PlanID, "8")
	for _, want := range []string{`id="mnt-leave-toggle"`, `type="checkbox"`, "연차 보기", "data-mnt-leaves", "mnt_leave_toggle.js"} {
		if !strings.Contains(out, want) {
			t.Fatalf("누락 %q", want)
		}
	}
	// 기본 체크, 라벨 전체가 클릭 영역(label for + 입력이 라벨 안)
	if !strings.Contains(out, `for="mnt-leave-toggle"`) || !strings.Contains(out, `id="mnt-leave-toggle" class="rounded border-gray-300" checked`) {
		t.Fatal("기본 체크/라벨 구조")
	}
	// 범례 순서: 연차 보기 → 완료 → 예정 → 확인 필요
	i0 := strings.Index(out, "연차 보기")
	i1 := strings.Index(out[i0:], "완료")
	i2 := strings.Index(out[i0:], "예정")
	i3 := strings.Index(out[i0:], "확인 필요")
	if i0 < 0 || i1 < 0 || !(i1 < i2 && i2 < i3) {
		t.Fatalf("범례 순서 %d %d %d", i1, i2, i3)
	}
	// 연차 블록은 서버에서 그대로 렌더(숨김은 클라이언트)
	if strings.Count(out, "data-mnt-leaves") < 1 {
		t.Fatal("연차 블록 속성")
	}
	// 연차 없는 달에도 체크박스는 있다
	out = mnt278Page(t, e, p.PlanID, "3")
	if !strings.Contains(out, `id="mnt-leave-toggle"`) {
		t.Fatal("연차 없는 달 체크박스 없음")
	}
	if strings.Contains(out, "data-mnt-leaves>") {
		t.Fatal("연차 없는 달에 연차 블록")
	}
}

func Test95_278_JSUnitAndCSS(t *testing.T) {
	root := filepath.Join(findTemplateRoot(t), "..")
	css, err := os.ReadFile(filepath.Join(root, "static", "vendor", "tailwind.css"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(css), "mnt-hide-leaves") {
		t.Fatal("숨김 CSS 없음")
	}
	js, _ := os.ReadFile(filepath.Join(root, "static", "js", "mnt_leave_toggle.js"))
	for _, w := range []string{"mnt.showLeaves", "DOMContentLoaded", "htmx:afterSwap", "try {"} {
		if !strings.Contains(string(js), w) {
			t.Fatalf("js 누락 %q", w)
		}
	}
}

func Test95_278_Browser(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	e, db, mnt, p := newMnt95107App(t)
	openID := insert105Visit(t, mnt, model.MaintenanceVisit{
		PlanID: p.PlanID, VisitDate: "2026-08-12", CustomerID: "c107a", ProductType: "KLAS", Assignee: "최혜영", ShortName: "해미",
	})
	// 같은 날 칩이 여러 개가 되도록 제품을 달리 넣는다(고유 인덱스: 계획·고객·제품·날짜).
	for i, pt := range []string{"KLAS", "KOLAS", "KOLIS", "SOLARS", "ETC"} {
		for _, cid := range []string{"c107b", "c107c"} {
			if _, err := mnt.InsertVisitFullID(model.MaintenanceVisit{
				PlanID: p.PlanID, VisitDate: "2026-08-12", CustomerID: cid, ProductType: pt, Assignee: "최혜영", ShortName: "추가" + string(rune('A'+i)),
			}); err != nil {
				t.Logf("건너뜀 %s/%s: %v", cid, pt, err)
			}
		}
	}
	if _, err := db.Exec(`INSERT INTO staff_leaves(leave_id,user_id,leave_date,leave_kind) VALUES ('sl278','admin-id','2026-08-12','annual')`); err != nil {
		t.Fatal(err)
	}
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	cmd := exec.Command("node", "95_278_mnt_leave_toggle_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(),
		"PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1",
		"BASE_URL="+srv.URL,
		"AUTH_COOKIE="+jwtCookie(t).Value,
		"PLAN_ID="+p.PlanID,
		"OPEN_VISIT="+openID,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") || strings.Contains(s, "playwright") && strings.Contains(s, "install") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}
