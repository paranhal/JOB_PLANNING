package handler

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"customer-support/internal/model"
)

// 95-262 #12: 지원업무도 사업 / 업무 구분 / 나중에 지정 중 하나로 연결해 등록할 수 있다.
func TestSupportRegisterLinkTargets95_262(t *testing.T) {
	v := setup191(t)
	if _, err := v.wb.DB().Exec(`INSERT INTO work_projects(project_id,name,status,org_id) VALUES ('WP262','지원 사업','active','O01')`); err != nil {
		t.Fatal(err)
	}
	form := func(title, lt, kind, project string) url.Values {
		f := createForm198(v, title, kind)
		f.Set("work_type", "support")
		if lt != "" {
			f.Set("link_target", lt)
		}
		if project != "" {
			f.Set("project_id", project)
		}
		return f
	}
	ok := []struct{ name, lt, kind, project string }{
		{"지원-사업", "project", "", "WP262"},
		{"지원-구분", "category", "service", ""},
		{"지원-나중에", "later", "", ""},
		{"지원-옛요청-사업", "", "", "WP262"}, // link_target 없는 옛 요청은 종전대로
	}
	for _, c := range ok {
		r := v.do("POST", "/workboard/tasks", form(c.name, c.lt, c.kind, c.project), v.admin)
		loc := r.Header().Get("Location")
		if r.Code != http.StatusSeeOther || strings.Contains(loc, "err=") {
			t.Errorf("%s: %d %s", c.name, r.Code, loc)
			continue
		}
		id := taskIDByTitle198(t, v, c.name)
		if id == "" {
			t.Errorf("%s: 업무가 만들어지지 않았다", c.name)
			continue
		}
		got, _ := v.wb.GetTask(id)
		if got == nil || got.WorkType != "support" || got.ProjectID != c.project {
			t.Errorf("%s: 저장값 %+v", c.name, got)
		}
		if k := v.wb.TaskActivityKind(id); k != c.kind {
			t.Errorf("%s: 업무 구분 %q want %q", c.name, k, c.kind)
		}
	}
	// 거절: 사업 연결인데 사업이 비었다(오류 코드 유지), 업무 구분 선택인데 구분이 없다.
	bad := []struct{ name, lt, kind string }{
		{"지원-사업없음", "project", ""},
		{"지원-구분없음", "category", ""},
	}
	for _, c := range bad {
		r := v.do("POST", "/workboard/tasks", form(c.name, c.lt, c.kind, ""), v.admin)
		loc := r.Header().Get("Location")
		if r.Code == http.StatusSeeOther && !strings.Contains(loc, "err=") {
			t.Errorf("%s: 거절돼야 하는데 저장됐다 %s", c.name, loc)
		}
		if taskIDByTitle198(t, v, c.name) != "" {
			t.Errorf("%s: 거절됐는데 업무가 만들어졌다", c.name)
		}
	}
	// 나중에 지정한 지원업무는 「분류 필요」로 표시되고, 사후에 구분을 붙일 수 있다.
	later := taskIDByTitle198(t, v, "지원-나중에")
	got, _ := v.wb.GetTask(later)
	if got == nil {
		t.Fatal("나중에 지정 업무가 없다")
	}
	tasks := []model.WorkTask{*got}
	(&WorkboardHandler{repo: v.wb}).fillCategoryMarks(tasks)
	if !tasks[0].NeedCategory {
		t.Errorf("분류 필요 표시가 없다: %+v", tasks[0])
	}
	if _, _, err := v.wb.SetTaskActivity(got.OrgID, later, "asset"); err != nil || v.wb.TaskActivityKind(later) != "asset" {
		t.Errorf("사후 지정 실패: %v", err)
	}
}
