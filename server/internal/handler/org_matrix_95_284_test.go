package handler

import (
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-284 §4.5: 조직 A/B/C × 역할 × 건 종류(AS·업무) × 상태(진행·완료) 격리 매트릭스.
// 각 건 제목에 「MX-소속-종류-상태[-수행조직]」 표식을 넣고, 화면 본문에 나오는 표식이 보는 사람이 볼 수 있는 것뿐인지 본다.
// 볼 수 있는 것: 소속=내 조직 이거나 수행 조직(perform_org_id)=내 조직. 비젼관리자·관리자는 전체.

type matrixItem struct {
	mark    string
	kind    string // as | task
	org     string
	perform string
}

func matrixServer(t *testing.T) (*echo.Echo, *repository.UserRepo, []matrixItem) {
	t.Helper()
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "matrix.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	_, _ = db.Exec(`PRAGMA foreign_keys=OFF`)
	_, _ = db.Exec(`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,kind,is_active,sort_order) VALUES
		('O02','O02','미디어사업팀','business',1,20),('O03','O03','SI사업팀','business',1,30)`)
	users := repository.NewUserRepo(db)
	for _, o := range []string{"O01", "O02", "O03"} {
		for _, r := range []struct{ suffix, role string }{{"adm", model.RoleOrgAdmin}, {"tech", model.RoleTech}} {
			u := model.User{Username: "mx" + o + r.suffix, PasswordHash: HashPassword("password10"), FullName: "MX" + o + r.suffix, Role: r.role, IsActive: true, OrgID: o, ProfileDone: true}
			if err := users.Create(&u); err != nil {
				t.Fatal(err)
			}
		}
	}
	vs := model.User{Username: "mxvs", PasswordHash: HashPassword("password10"), FullName: "MXvs", Role: model.RoleVisionAdmin, IsActive: true, ProfileDone: true}
	if err := users.Create(&vs); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Exec(`INSERT INTO customers (customer_id, org_name, official_name, is_active, org_id) VALUES ('c','매트릭스기관','매트릭스기관',1,'O01')`); err != nil {
		t.Fatal(err)
	}
	var items []matrixItem
	wb := repository.NewWBRepo(db)
	add := func(kind, org, perform, st string) {
		mark := fmt.Sprintf("MX-%s-%s-%s", org, kind, st)
		if perform != "" {
			mark += "-to" + perform
		}
		mark += "#" // 다른 표식의 앞부분과 겹치지 않게 끝을 닫는다
		it := matrixItem{mark, kind, org, perform}
		items = append(items, it)
		switch kind {
		case "as":
			status := "received"
			if st == "done" {
				status = "completed"
			}
			as := &model.ASReceipt{CustomerID: "c", Symptom: mark, Status: status, OrgID: org,
				ReceiptDatetime: time.Date(2026, 10, 19, 9, 0, 0, 0, time.Local)}
			if err := repository.NewASRepo(db).Create(as); err != nil {
				t.Fatal(err)
			}
			if perform != "" {
				if _, err := db.Exec(`UPDATE as_receipts SET perform_org_id=? WHERE as_id=?`, perform, as.ASID); err != nil {
					t.Fatal(err)
				}
			}
		case "task":
			status := model.WBTaskWaiting
			if st == "done" {
				status = model.WBTaskComplete
			}
			task := &model.WorkTask{WorkType: model.WBWorkAdmin, Title: mark, OrgID: org, Status: status,
				WorkDate: "2026-10-19", DueDate: "2026-10-19", StartTime: "09:00", EndTime: "09:30", DurationMin: 30}
			if err := wb.CreateTask(task); err != nil {
				t.Fatal(err)
			}
			if perform != "" {
				if _, err := db.Exec(`UPDATE work_tasks SET perform_org_id=? WHERE task_id=?`, perform, task.TaskID); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	for _, o := range []string{"O01", "O02", "O03"} {
		for _, k := range []string{"as", "task"} {
			for _, st := range []string{"open", "done"} {
				add(k, o, "", st)
			}
		}
	}
	// 소속은 O01, 수행은 O02 로 확정된 건(cross) — O02 에서도 보이고 O03 에서는 안 보인다.
	add("as", "O01", "O02", "open")
	add("task", "O01", "O02", "open")

	e := echo.New()
	e.Renderer = NewRenderer()
	h := New(db)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.Use(h.Auth.RequireActiveRole)
	g.GET("/as", h.AS.List)
	g.GET("/work/all", h.Work.ListAll)
	g.GET("/workboard/board", h.Workboard.Board)
	return e, users, items
}

func matrixVisible(it matrixItem, viewerOrg string) bool {
	if viewerOrg == "" { // 비젼관리자
		return true
	}
	return it.org == viewerOrg || it.perform == viewerOrg
}

// 보는 화면별로 「그 종류 건이 실제로 나오는 화면」인지 양성 대조로 확인한다(표식이 아예 안 나오는 화면이면 매트릭스가 무의미하므로).
var matrixPages = []struct {
	path  string
	kinds []string // 이 화면이 보여 줘야 하는 종류
}{
	{"/as?mine=0", []string{"as"}},
	{"/work/all", []string{"task"}},
}

func TestOrgIsolationMatrix(t *testing.T) {
	e, users, items := matrixServer(t)
	viewers := []struct{ user, org string }{
		{"mxO01adm", "O01"}, {"mxO01tech", "O01"},
		{"mxO02adm", "O02"}, {"mxO02tech", "O02"},
		{"mxO03adm", "O03"}, {"mxO03tech", "O03"},
		{"mxvs", ""},
	}
	for _, pg := range matrixPages {
		sawOwn := map[string]bool{}
		for _, v := range viewers {
			u := mustUserByName(t, users, v.user)
			rec := doGetWith(t, e, pg.path, jwtCookieUser(t, u))
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s: %d %.300s", v.user, pg.path, rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			for _, it := range items {
				has := strings.Contains(body, it.mark)
				kindShown := false
				for _, k := range pg.kinds {
					if k == it.kind {
						kindShown = true
					}
				}
				if !kindShown {
					continue
				}
				if has && !matrixVisible(it, v.org) {
					t.Errorf("누출: %s(%s)가 %s 화면에서 %s 를 봄", v.user, v.org, pg.path, it.mark)
				}
				if !has && matrixVisible(it, v.org) && strings.HasSuffix(it.mark, "-open#") || !has && matrixVisible(it, v.org) && it.perform != "" {
					t.Errorf("누락: %s(%s)가 %s 화면에서 보여야 할 %s 를 못 봄", v.user, v.org, pg.path, it.mark)
				}
				if has {
					sawOwn[v.user] = true
				}
			}
		}
		// 양성 대조: 비젼관리자와 O01 조직관리자는 이 화면에서 최소 한 건은 본다.
		for _, u := range []string{"mxvs", "mxO01adm"} {
			if !sawOwn[u] {
				t.Errorf("%s: %s 에서 표식이 하나도 안 나옴 — 화면이 건을 안 보여 주거나 표식이 가려짐", u, pg.path)
			}
		}
	}
}

func matrixSeen(body string, items []matrixItem, kind string) []string {
	var out []string
	for _, it := range items {
		if it.kind == kind && strings.Contains(body, it.mark) {
			out = append(out, strings.TrimSuffix(it.mark, "#"))
		}
	}
	sort.Strings(out)
	return out
}

// 도서관(O01) 소속 사용자의 AS 관리 화면 골든. 95-284 전후로 도서관 사용자가 보는 AS 가 달라지면 안 된다:
// 자기 조직 건(진행·완료)과, 수행 조직이 O01 로 확정된 건만. 타 조직 건·타 조직 소속 → O02 수행 건의 O03 노출은 없다.
func TestLibraryOrgASGolden(t *testing.T) {
	e, users, items := matrixServer(t)
	for _, tc := range []struct {
		user string
		want []string
	}{
		{"mxO01adm", []string{"MX-O01-as-done", "MX-O01-as-open", "MX-O01-as-open-toO02"}},
		{"mxO02adm", []string{"MX-O01-as-open-toO02", "MX-O02-as-done", "MX-O02-as-open"}},
		{"mxO03adm", []string{"MX-O03-as-done", "MX-O03-as-open"}},
	} {
		rec := doGetWith(t, e, "/as?mine=0", jwtCookieUser(t, mustUserByName(t, users, tc.user)))
		got := matrixSeen(rec.Body.String(), items, "as")
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s /as 골든 불일치\n got  %v\n want %v", tc.user, got, tc.want)
		}
	}
}
