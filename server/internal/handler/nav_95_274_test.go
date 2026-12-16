package handler

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"customer-support/internal/model"
	"customer-support/internal/repository"

	"github.com/labstack/echo/v4"
)

// 95-274: 「예전 화면 보기」 그룹을 없애고 일일 업무 등록·오늘 업무·전체 업무·보고서·출력물을 상위로 올렸다.

func nav274Ctxs() map[string]MenuCtx {
	mk := func(r string) MenuCtx {
		return MenuCtx{Role: r, LoginRole: r, ShowProjects: true, Perms: model.DefaultPermissions(r)}
	}
	return map[string]MenuCtx{
		"vision": visionMenuCtx(), "org": mk(model.RoleOrgAdmin),
		"sales": mk(model.RoleSales), "tech": mk(model.RoleTech), "support": mk(model.RoleSupport),
	}
}

func Test95_274_SidebarTopLevelItemsAllRoles(t *testing.T) {
	want := []string{"/workboard/register", "/work", "/work/all"}
	for name, ctx := range nav274Ctxs() {
		res := FilterNav(ctx, NavDashboard, NavBadges{Assign: 4})
		var top []NavItemView
		for _, g := range res.Groups {
			if g.ID == "work" {
				top = g.Items
			}
		}
		labels := map[string]NavItemView{}
		for _, it := range top {
			labels[it.Href] = it
			if strings.Contains(it.Label, "예전") {
				t.Errorf("%s: 「예전」 문구가 남았다 %q", name, it.Label)
			}
			for _, ch := range it.Children {
				if strings.Contains(ch.Label, "예전") {
					t.Errorf("%s: 하위에 「예전」 %q", name, ch.Label)
				}
			}
		}
		for _, h := range want {
			if _, ok := labels[h]; !ok {
				t.Errorf("%s: 상위 항목 %s 없음", name, h)
			}
		}
		if labels["/work"].Label != "오늘 업무" || labels["/workboard/register"].Label != "일일 업무 등록" || labels["/work/all"].Label != "전체 업무" {
			t.Errorf("%s: 라벨 %+v", name, labels)
		}
		if labels["/work"].Badge != 4 {
			t.Errorf("%s: 오늘 업무에 Assign 배지 4 가 필요 %d", name, labels["/work"].Badge)
		}
		for _, h := range []string{"/workboard/register", "/work/all"} {
			if labels[h].Badge != 0 {
				t.Errorf("%s: %s 에는 배지가 없어야 한다", name, h)
			}
		}
		for _, h := range []string{"/meeting", "/meeting/weekly", "/meeting/weekly/me", "/as?legacy=1"} {
			if containsHref(collectNavHrefs(res.Groups), h) {
				t.Errorf("%s: 사이드바에 %s 가 남았다", name, h)
			}
		}
	}
}

func Test95_274_NoLegacyViewsString(t *testing.T) {
	for _, g := range navDefinition() {
		var walk func(items []navDefItem)
		walk = func(items []navDefItem) {
			for _, it := range items {
				if it.ID == "legacy_views" || strings.Contains(it.Label, "예전") {
					t.Errorf("정의에 예전 항목: %s %q", it.ID, it.Label)
				}
				walk(it.Children)
			}
		}
		walk(g.Items)
	}
	if got := oldSidebarUnreachable(visionMenuCtx()); len(got) != 0 {
		t.Fatalf("도달 분류 누락 %v", got)
	}
}

func Test95_274_ReportsPermissionUnchanged(t *testing.T) {
	for name, ctx := range nav274Ctxs() {
		res := FilterNav(ctx, NavDashboard, NavBadges{})
		got := containsHref(collectNavHrefs(res.Groups), "/stats/reports")
		if got != ctx.visStatsCore() {
			t.Errorf("%s: 보고서·출력물 노출 %v 권한 판정 %v", name, got, ctx.visStatsCore())
		}
	}
	// 통계 권한을 뺀 계정(관찰자 아님)은 숨는다.
	ctx := MenuCtx{Role: "", LoginRole: "", ShowProjects: true}
	if containsHref(collectNavHrefs(FilterNav(ctx, NavDashboard, NavBadges{}).Groups), "/stats/reports") {
		t.Fatal("권한 없는 계정에 보고서·출력물이 보인다")
	}
}

func Test95_274_RemovedRoutesStillReachable(t *testing.T) {
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "n274.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	repository.NewUserRepo(db).EnsureAdmin(HashPassword("admin"))
	e := echo.New()
	e.Renderer = NewRenderer()
	h := New(db)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.GET("/meeting", h.Meeting.Show)
	g.GET("/meeting/weekly", h.Meeting.Weekly)
	g.GET("/meeting/weekly/me", h.Meeting.WeeklyMe)
	g.GET("/as", h.AS.List)
	for _, p := range []string{"/meeting", "/meeting/weekly", "/meeting/weekly/me", "/as?legacy=1"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, p, nil)
		req.AddCookie(jwtCookie(t))
		e.ServeHTTP(rec, req)
		if rec.Code >= 400 {
			t.Errorf("%s 직접 접근 %d", p, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "예전 화면 보기") {
			t.Errorf("%s: 사이드바에 「예전 화면 보기」 문자열이 있다", p)
		}
	}
}

func Test95_274_BoardAndAsLinksStillPresent(t *testing.T) {
	// 회의 보드·AS 화면의 예전 화면 링크는 그대로 둔다(사이드바에서 뺀 화면으로 가는 유일한 길).
	if !strings.Contains(readTemplate274(t, "meeting/board.html"), `href="/meeting"`) {
		t.Fatal("회의 보드의 예전 화면 링크가 사라졌다")
	}
}

func readTemplate274(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(findTemplateRoot(t), rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
