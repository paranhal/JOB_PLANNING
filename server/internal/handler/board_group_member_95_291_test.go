package handler

import (
	"path/filepath"
	"strings"
	"testing"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-291: 업무 그룹으로 넣은 AS·업무는 구성원마다 카드가 있고, 일정표에서도 구성원마다 보인다.
func TestGroupMemberCardsKeepOwnDedupKey(t *testing.T) {
	main := model.WorkTask{SourceType: model.WBSourceAS, SourceID: "R1"}
	member := model.WorkTask{SourceType: model.WBSourceAS, SourceID: "R1", SourceRole: "member:USR-2"}
	other := model.WorkTask{SourceType: model.WBSourceAS, SourceID: "R1", SourceRole: "member:USR-3"}
	if taskDedupKey(main) == taskDedupKey(member) || taskDedupKey(member) == taskDedupKey(other) {
		t.Fatalf("구성원 카드 키가 겹침: %s %s %s", taskDedupKey(main), taskDedupKey(member), taskDedupKey(other))
	}
	grp := model.WorkTask{SourceType: model.WBSourceWorkGroup, SourceID: "WT-1", SourceRole: "member:USR-2"}
	grp2 := model.WorkTask{SourceType: model.WBSourceWorkGroup, SourceID: "WT-1", SourceRole: "member:USR-3"}
	if taskDedupKey(grp) == taskDedupKey(grp2) {
		t.Fatal("그룹 업무 구성원끼리 키가 겹침")
	}
	// 같은 AS 의 일반 업무는 여전히 한 장
	if taskDedupKey(main) != "as:R1" {
		t.Fatalf("원 업무 키 %s", taskDedupKey(main))
	}
	// 카드(WBCard) 키도 같다
	cm := model.WBCard{Kind: "task", Category: model.WBSourceAS, SourceHref: "/as/R1/action", TaskID: "WT-2", SourceRole: "member:USR-2"}
	cp := model.WBCard{Kind: "task", Category: model.WBSourceAS, SourceHref: "/as/R1/action", TaskID: "WT-1"}
	if cardDedupKey(cm) == cardDedupKey(cp) {
		t.Fatalf("카드 키가 겹침: %s", cardDedupKey(cm))
	}
}

// 95-292: 그룹 구성원이 아닌 조직관리자도 일정표에서 「그룹 포함/개인만」을 보고, 그룹 업무가 「그룹 포함」일 때 보인다.
func TestOrgAdminSeesGroupToggleAndGroupTasks(t *testing.T) {
	e, db, kim, _, repo := seedPersonalBoard(t, "sqlite", filepath.Join(t.TempDir(), "g292.db"))
	users := repository.NewUserRepo(db)
	oa, _ := users.GetByUsername("oa01")
	wg := repository.NewWorkGroupRepo(db)
	g := &model.WorkGroup{Name: "도서관그룹", OrgID: model.OrgIDLibrary, LeaderID: kim.UserID, Status: model.WorkGroupActive}
	if err := wg.CreateWithMembers(model.WorkGroupActor{UserID: oa.UserID, OrgID: model.OrgIDLibrary, Role: model.RoleOrgAdmin}, g, []string{kim.UserID}, kim.UserID); err != nil {
		t.Fatal(err)
	}
	day := "2026-10-15"
	tk := &model.WorkTask{Title: "그룹업무카드", WorkDate: day, DueDate: day, StartTime: "09:00", EndTime: "09:30",
		OrgID: model.OrgIDLibrary, Assignee: kim.FullName, AssigneeUserID: kim.UserID, Status: model.WBTaskWaiting,
		WorkType: model.WBWorkAdmin, WorkGroupID: g.GroupID}
	if err := repo.CreateTask(tk); err != nil {
		t.Fatal(err)
	}
	rec := doGetWith(t, e, "/workboard/board?view=month&date="+day+"&scope=with", jwtCookieUser(t, oa))
	body := rec.Body.String()
	if !strings.Contains(body, "그룹 포함") {
		t.Fatal("조직관리자 일정표에 그룹 포함/개인만 토글이 없다")
	}
	if !strings.Contains(body, "그룹업무카드") {
		t.Fatal("그룹 포함인데 그룹 업무가 안 보인다")
	}
	rec = doGetWith(t, e, "/workboard/board?view=month&date="+day+"&scope=personal", jwtCookieUser(t, oa))
	if strings.Contains(rec.Body.String(), "그룹업무카드") {
		t.Fatal("개인만인데 그룹 업무가 보인다")
	}
}

// 95-292: 그룹 AS 업무가 구성원(최혜영) 본인의 일일 업무 등록 월간 화면에 나온다.
func TestRegisterMonthShowsGroupMemberASTask(t *testing.T) {
	e, db, kim, _, repo := seedPersonalBoard(t, "sqlite", filepath.Join(t.TempDir(), "g292b.db"))
	users := repository.NewUserRepo(db)
	oa, _ := users.GetByUsername("oa01")
	wg := repository.NewWorkGroupRepo(db)
	g := &model.WorkGroup{Name: "도서관그룹", OrgID: model.OrgIDLibrary, LeaderID: oa.UserID, Status: model.WorkGroupActive}
	if err := wg.CreateWithMembers(model.WorkGroupActor{UserID: oa.UserID, OrgID: model.OrgIDLibrary, Role: model.RoleOrgAdmin}, g, []string{kim.UserID}, kim.UserID); err != nil {
		t.Fatal(err)
	}
	mk := func(role, who, uid string) {
		tk := &model.WorkTask{Title: "[AS]그룹AS_R9", WorkDate: "2026-12-14", DueDate: "2026-12-21", StartTime: "18:00", EndTime: "18:30",
			OrgID: model.OrgIDLibrary, Assignee: who, AssigneeUserID: uid, Status: model.WBTaskWaiting, WorkType: model.WBWorkAS,
			SourceType: model.WBSourceAS, SourceID: "R9", SourceRole: role, WorkGroupID: g.GroupID}
		if err := repo.CreateTask(tk); err != nil {
			t.Fatal(err)
		}
	}
	mk("", "도서관관리자", oa.UserID)
	mk("member:"+kim.UserID, kim.FullName, kim.UserID)
	for _, p := range []struct {
		who *model.User
		q   string
	}{{kim, "&scope=all"}, {kim, ""}, {oa, ""}} {
		rec := doGetWith(t, e, "/workboard/register?view=month&date=2026-12-14"+p.q, jwtCookieUser(t, p.who))
		body := rec.Body.String()
		if n := strings.Count(body, "그룹AS_R9"); n == 0 {
			t.Errorf("%s %q: 월간 화면에 그룹 AS 카드가 없다", p.who.FullName, p.q)
		} else {
			t.Logf("%s %q: 카드 %d", p.who.FullName, p.q, n)
		}
	}
}
