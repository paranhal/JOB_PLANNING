package handler

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"customer-support/internal/model"
)

func it283(id, title, workType, src, srcID, status, work, due, complete string) boardItem {
	return boardItem{
		Task: model.WorkTask{TaskID: id, Title: title, WorkType: workType, SourceType: src, SourceID: srcID,
			Status: status, WorkDate: work, DueDate: due, CompleteDate: complete, StartTime: "09:00"},
		PlaceDate: work, DedupKey: id, Href: "/x/" + id, DateLabel: work,
	}
}

func Test95_283_ItemsMatchCountsAndNoDuplicates(t *testing.T) {
	today := "2026-12-17"
	prev := boardPrevWorkday(today)
	items := []boardItem{
		it283("a", "행정오늘", model.WBWorkAdmin, "", "", model.WBTaskWaiting, today, today, ""),
		it283("b", "AS오늘", model.WBWorkAS, model.WBSourceAS, "AS-1", model.WBTaskWaiting, today, today, ""),
		it283("c", "점검완료", model.WBWorkMaintenance, model.WBSourceMaintenance, "V-1", model.WBTaskComplete, today, today, today),
		it283("d", "지연큰", model.WBWorkAdmin, "", "", model.WBTaskWaiting, "2026-12-01", "2026-12-02", ""),
		it283("e", "지연작", model.WBWorkAdmin, "", "", model.WBTaskWaiting, "2026-12-10", "2026-12-11", ""),
		it283("f", "전일완료", model.WBWorkSales, "", "", model.WBTaskComplete, prev, prev, prev),
		it283("a", "행정오늘중복", model.WBWorkAdmin, "", "", model.WBTaskWaiting, today, today, ""),
	}
	items[6].DedupKey = "a"
	sm := buildBoardSummary(items, boardViewDay, today, today, today, prev)
	total := 0
	seen := map[string]string{}
	for _, c := range sm.Cards {
		for _, r := range c.Rows {
			want := r.N
			if len(r.Items) != want || r.Total != want {
				t.Errorf("%s/%s: Items=%d N=%d Total=%d", c.Key, r.Key, len(r.Items), r.N, r.Total)
			}
			for _, x := range r.Items {
				if prevCard, dup := seen[x.Key]; dup {
					t.Errorf("%s 가 %s 와 %s 두 카드에 들어감", x.Key, prevCard, c.Key)
				}
				seen[x.Key] = c.Key
				total++
			}
		}
		if got := len(c.AllItems()); got != func() int {
			n := 0
			for _, r := range c.Rows {
				n += len(r.Items)
			}
			return n
		}() {
			t.Errorf("%s 전체=%d", c.Key, got)
		}
	}
	if total != uniqueBoardItems(items) {
		t.Errorf("카드 합 %d != 중복 제거 업무 수 %d", total, uniqueBoardItems(items))
	}
}

func Test95_283_DelaySortAndEmbedHref(t *testing.T) {
	today := "2026-12-17"
	items := []boardItem{
		it283("e", "지연작", model.WBWorkAdmin, "", "", model.WBTaskWaiting, "2026-12-10", "2026-12-11", ""),
		it283("d", "지연큰", model.WBWorkAdmin, "", "", model.WBTaskWaiting, "2026-12-01", "2026-12-02", ""),
	}
	for i := range items {
		ds := boardItemDelayState(items[i], today)
		items[i].OverdueDays = ds.Days
	}
	sm := buildBoardSummary(items, boardViewDay, today, today, today, boardPrevWorkday(today))
	all := sm.Cards[3].AllItems()
	if len(all) != 2 || all[0].Title != "지연큰" || all[1].Title != "지연작" {
		t.Fatalf("지연일 내림차순이 아님: %+v", all)
	}
	cases := []struct {
		t    model.WorkTask
		want string
	}{
		{model.WorkTask{SourceType: model.WBSourceAS, SourceID: "AS-1"}, model.ASEmbedHref("AS-1")},
		{model.WorkTask{SourceType: model.WBSourceMaintenance, SourceID: "V-1"}, "/maintenance/visits/V-1?embed=1"},
		{model.WorkTask{TaskID: "T1", WorkType: model.WBWorkProjectWork}, "/workboard/tasks/T1?embed=1"},
		{model.WorkTask{TaskID: "T2", WorkType: model.WBWorkAdmin}, "/workboard/tasks/T2?embed=1"},
		{model.WorkTask{TaskID: "ext:9", WorkType: model.WBWorkAdmin}, ""},
	}
	for _, c := range cases {
		if got := summaryEmbedHref(c.t); got != c.want {
			t.Errorf("%+v: %q want %q", c.t, got, c.want)
		}
	}
}

func Test95_283_ReassignLabel(t *testing.T) {
	it := it283("a", "타팀", model.WBWorkAdmin, "", "", model.WBTaskWaiting, "2026-12-17", "2026-12-17", "")
	it.AssigneeName = "SI담당C"
	it.AssigneeReassign = true
	got := newBoardSummaryItem(it, summaryKindAdm)
	if got.Assignee != "담당 재배정 필요" || strings.Contains(got.Assignee, "SI담당C") {
		t.Fatalf("담당 표기=%q", got.Assignee)
	}
}

func Test95_283_HTTPOnlyNonZeroOpenAndOrgIsolation(t *testing.T) {
	e, db, me, _, repo := seedPersonalBoard(t, "sqlite", filepath.Join(t.TempDir(), "d283.db"))
	ck := jwtCookieUser(t, me)
	today := time.Now().Format(dateLayout)
	mustCreateBoardTask(t, repo, "행정283", today, "09:00", "10:00", model.OrgIDLibrary, me.FullName, me.UserID, model.WBTaskWaiting, model.WBWorkAdmin)
	if _, err := db.Exec(`UPDATE work_tasks SET org_id='O99' WHERE 1=0`); err != nil {
		t.Fatal(err)
	}
	other := &model.WorkTask{Title: "타조직업무283", WorkDate: today, DueDate: today, OrgID: "O99", Assignee: "타인", WorkType: model.WBWorkAdmin, Status: model.WBTaskWaiting}
	if err := repo.CreateTask(other); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"view=summary&date=" + today + "&auto=0", "view=summary&range=week&date=" + today + "&auto=0", "view=summary&range=month&date=" + today + "&auto=0"} {
		rec := doGetWith(t, e, "/workboard/board?"+q, ck)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d", q, rec.Code)
		}
		body := rec.Body.String()
		if strings.Contains(body, "타조직업무283") {
			t.Errorf("%s: 다른 조직 업무가 노출됨", q)
		}
		if !strings.Contains(body, "data-summary-detail") || !strings.Contains(body, "summary_popup.js") {
			t.Errorf("%s: 팝업 골격 없음", q)
		}
		// data-summary-open 은 건수>0 행·전체 버튼만. 팝업 본문(data-summary-pop)과 1:1 로 짝이 맞아야 한다.
		opens := regexp.MustCompile(`data-summary-open="([^"]+)"`).FindAllStringSubmatch(body, -1)
		for _, m := range opens {
			if !strings.Contains(body, `data-summary-pop="`+m[1]+`"`) {
				t.Errorf("%s: %s 버튼에 팝업이 없음", q, m[1])
			}
		}
		if strings.Contains(q, "range=") == false && !strings.Contains(body, "행정283") {
			t.Errorf("%s: 오늘 업무가 목록 팝업에 없음", q)
		}
	}
}

func Test95_283_Browser(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	e, db, me, _, repo := seedPersonalBoard(t, "sqlite", filepath.Join(t.TempDir(), "b283.db"))
	today := time.Now().Format(dateLayout)
	mustCreateBoardTask(t, repo, "행정283", today, "09:00", "10:00", model.OrgIDLibrary, me.FullName, me.UserID, model.WBTaskWaiting, model.WBWorkAdmin)
	seed172AS(t, db, "AS283", me.FullName)
	for _, tk := range []*model.WorkTask{
		{Title: "AS283", WorkDate: today, DueDate: today, OrgID: model.OrgIDLibrary, Assignee: me.FullName, AssigneeUserID: me.UserID, WorkType: model.WBWorkAS, SourceType: model.WBSourceAS, SourceID: "AS283", Status: model.WBTaskWaiting},
		{Title: "점검283", WorkDate: today, DueDate: today, OrgID: model.OrgIDLibrary, Assignee: me.FullName, AssigneeUserID: me.UserID, WorkType: model.WBWorkMaintenance, SourceType: model.WBSourceMaintenance, SourceID: "V-283", Status: model.WBTaskWaiting},
	} {
		if err := repo.CreateTask(tk); err != nil {
			t.Fatal(err)
		}
	}
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	cmd := exec.Command("node", "95_283_summary_popup_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"USER_COOKIE="+jwtCookieUser(t, me).Value, "TODAY="+today)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") || strings.Contains(s, "playwright") && strings.Contains(s, "install") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}
