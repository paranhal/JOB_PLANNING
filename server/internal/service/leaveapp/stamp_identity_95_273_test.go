package leaveapp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"customer-support/internal/model"
	"customer-support/internal/repository"
	"customer-support/internal/service/approval"
	"customer-support/internal/service/leavecalc"
)

// 95-273: 조직관리자 계정에 연결한 실제 사용자로 승인란을 해석한다. 사인 PNG 는 코드로 만든 소형 이미지.
type linkEnv struct {
	svc          *Service
	head, staff  string
	real         string
	users        *repository.UserRepo
	approveStamp func(t *testing.T) (id string)
}

func setupLink273(t *testing.T) *linkEnv {
	t.Helper()
	svc, head, staff := testSvc(t)
	users := repository.NewUserRepo(svc.DB)
	real := &model.User{Username: "real273", PasswordHash: "x", FullName: "홍길동", Role: model.RoleTech, IsActive: true, OrgID: "O01"}
	if err := users.Create(real); err != nil {
		t.Fatal(err)
	}
	e := &linkEnv{svc: svc, head: head, staff: staff, real: real.UserID, users: users}
	return e
}

func (e *linkEnv) link(t *testing.T, id string) {
	t.Helper()
	if _, err := e.svc.DB.Exec(`UPDATE users SET linked_user_id=? WHERE user_id=?`, id, e.head); err != nil {
		t.Fatal(err)
	}
}

func (e *linkEnv) sign(t *testing.T, userID string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.png")
	if err := os.WriteFile(p, tinyPNG(t), 0644); err != nil {
		t.Fatal(err)
	}
	if err := e.users.UpdateSignaturePath(userID, p); err != nil {
		t.Fatal(err)
	}
}

func (e *linkEnv) approved(t *testing.T) string {
	t.Helper()
	id, err := e.svc.Submit(approval.Actor{UserID: e.staff, OrgID: "O01", Role: model.RoleTech, Name: "직원"}, Input{
		TypeKey: leavecalc.TypeAnnual, PeriodMode: "days",
		StartDate: "2026-08-20", EndDate: "2026-08-20", Reason: "연결",
	})
	if err != nil {
		t.Fatal(err)
	}
	inbox, _ := e.svc.Eng.ListInbox("O01", e.head, "2026-08-07")
	if len(inbox) == 0 {
		t.Fatal("inbox")
	}
	if err := e.svc.Eng.Approve(approval.Actor{UserID: e.head, OrgID: "O01", Role: model.RoleOrgAdmin, Name: "팀장"}, inbox[0].RequestID, "", ""); err != nil {
		t.Fatal(err)
	}
	return id
}

func approverCell(t *testing.T, e *linkEnv, id string) StampCell {
	t.Helper()
	return e.svc.StampCells(mustLeave(t, e.svc, id))[2]
}

func Test95_273_Resolve(t *testing.T) {
	t.Run("연결+계정 사인 → 계정 사인", func(t *testing.T) {
		e := setupLink273(t)
		e.link(t, e.real)
		e.sign(t, e.head)
		e.sign(t, e.real)
		c := approverCell(t, e, e.approved(t))
		if !c.HasImage {
			t.Fatalf("계정 사인이 보여야 함 %+v", c)
		}
		png, _, tip := e.svc.resolveStampIdentity(e.head)
		if len(png) == 0 || tip != "" {
			t.Fatalf("계정 사인 우선: tip=%q", tip)
		}
	})
	t.Run("연결+계정 사인 없음+연결 사용자 사인 → 연결 사용자 사인", func(t *testing.T) {
		e := setupLink273(t)
		e.link(t, e.real)
		e.sign(t, e.real)
		id := e.approved(t)
		c := approverCell(t, e, id)
		if !c.HasImage || strings.Contains(c.Tip, "팀장") == false || !strings.Contains(c.Tip, "연결 사용자") {
			t.Fatalf("%+v", c)
		}
		doc, _, err := e.svc.FillHWPX(id)
		if err != nil {
			t.Fatal(err)
		}
		sec := hwpxSection0(t, doc)
		if strings.Count(sec, `binaryItemIDRef="sig`) != 1 || strings.Contains(sec, "홍길동") {
			t.Fatal("HWPX 승인 칸은 그림만이어야 한다")
		}
	})
	t.Run("연결+둘 다 없음 → 연결 사용자 이름(그림 없음)", func(t *testing.T) {
		e := setupLink273(t)
		e.link(t, e.real)
		id := e.approved(t)
		c := approverCell(t, e, id)
		if c.HasImage || c.Name != "홍길동" || !strings.Contains(c.Tip, "연결 사용자") {
			t.Fatalf("%+v", c)
		}
		doc, _, err := e.svc.FillHWPX(id)
		if err != nil {
			t.Fatal(err)
		}
		sec := hwpxSection0(t, doc)
		if !strings.Contains(sec, "홍길동") || strings.Contains(sec, `binaryItemIDRef="sig`) {
			t.Fatal("HWPX 승인 칸은 이름만(이미지 박스 없음)")
		}
		if strings.Contains(sec, ">팀장<") {
			t.Fatal("계정명이 남았다")
		}
	})
	t.Run("연결 없음 → 기존 동작", func(t *testing.T) {
		e := setupLink273(t)
		c := approverCell(t, e, e.approved(t))
		if c.Name != "팀장" || strings.Contains(c.Tip, "연결 사용자") {
			t.Fatalf("%+v", c)
		}
	})
	t.Run("무효 연결(비활성·조직 불일치·관리 등급·삭제) → 기존 동작", func(t *testing.T) {
		for name, q := range map[string]string{
			"비활성":  `UPDATE users SET is_active=0 WHERE user_id=?`,
			"조직":   `UPDATE users SET org_id='O02' WHERE user_id=?`,
			"관리등급": `UPDATE users SET role='org_admin' WHERE user_id=?`,
			"삭제":   `UPDATE users SET deleted_at='2026-08-01 00:00:00' WHERE user_id=?`,
		} {
			e := setupLink273(t)
			e.link(t, e.real)
			if _, err := e.svc.DB.Exec(q, e.real); err != nil {
				t.Fatal(err)
			}
			c := approverCell(t, e, e.approved(t))
			if c.Name != "팀장" || strings.Contains(c.Tip, "연결 사용자") {
				t.Fatalf("%s: %+v", name, c)
			}
		}
	})
	t.Run("일반 계정에 연결값이 있어도 무시", func(t *testing.T) {
		e := setupLink273(t)
		if _, err := e.svc.DB.Exec(`UPDATE users SET linked_user_id=? WHERE user_id=?`, e.real, e.staff); err != nil {
			t.Fatal(err)
		}
		_, name, tip := e.svc.resolveStampIdentity(e.staff)
		if name != "직원" || tip != "" {
			t.Fatalf("name=%q tip=%q", name, tip)
		}
	})
	t.Run("승인 이력의 처리자는 계정 그대로", func(t *testing.T) {
		e := setupLink273(t)
		e.link(t, e.real)
		id := e.approved(t)
		var by string
		_ = e.svc.DB.QueryRow(`SELECT COALESCE(s.acted_by,'') FROM approval_steps s JOIN approval_requests r ON r.request_id=s.request_id WHERE r.doc_id=? AND s.status='approved'`, id).Scan(&by)
		if by != e.head {
			t.Fatalf("acted_by=%q want 계정 %q", by, e.head)
		}
	})
}

func Test95_273_DelegateKeepsMark(t *testing.T) {
	e := setupLink273(t)
	// 조직관리자 계정(head)에 연결을 두고, 대결자가 처리해도 대결자 본인 표시 + (대결) 이 유지된다.
	e.link(t, e.real)
	dep := &model.User{Username: "dep273", PasswordHash: "x", FullName: "대리인", Role: model.RoleTech, IsActive: true, OrgID: "O01"}
	if err := e.users.Create(dep); err != nil {
		t.Fatal(err)
	}
	headAct := approval.Actor{UserID: e.head, OrgID: "O01", Role: model.RoleOrgAdmin, Name: "팀장"}
	if _, err := e.svc.Eng.CreateDelegation(headAct, "O01", e.head, dep.UserID, "2026-08-01", "2026-08-31", approval.SrcHead, ""); err != nil {
		t.Fatal(err)
	}
	id, err := e.svc.Submit(approval.Actor{UserID: e.staff, OrgID: "O01", Role: model.RoleTech, Name: "직원"}, Input{
		TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: "2026-08-11", EndDate: "2026-08-11", Reason: "대결",
	})
	if err != nil {
		t.Fatal(err)
	}
	din, _ := e.svc.Eng.ListInbox("O01", dep.UserID, "2026-08-07")
	if len(din) == 0 {
		t.Fatal("대결 inbox")
	}
	if err := e.svc.Eng.Approve(approval.Actor{UserID: dep.UserID, OrgID: "O01", Role: model.RoleTech, Name: "대리인"}, din[0].RequestID, "", ""); err != nil {
		t.Fatal(err)
	}
	c := approverCell(t, e, id)
	if c.Name != "대리인" || !strings.Contains(c.Mark, "대결") {
		t.Fatalf("%+v", c)
	}
}

func Test95_273_DelegateOrgAdminUsesLinked(t *testing.T) {
	e := setupLink273(t)
	// 대결 처리자가 조직관리자 계정이면 같은 해석을 적용한다.
	adm2 := &model.User{Username: "adm273b", PasswordHash: "x", FullName: "관리자B", Role: model.RoleOrgAdmin, IsActive: true, OrgID: "O01", LinkedUserID: e.real}
	if err := e.users.Create(adm2); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.DB.Exec(`UPDATE users SET linked_user_id=? WHERE user_id=?`, e.real, adm2.UserID); err != nil {
		t.Fatal(err)
	}
	_, name, tip := e.svc.resolveStampIdentity(adm2.UserID)
	if name != "홍길동" || tip == "" {
		t.Fatalf("name=%q tip=%q", name, tip)
	}
}

// HWPX273_OUT 이 있으면 수동 확인용(한컴) 샘플을 쓴다. 사인은 코드로 만든 가짜 PNG.
func Test95_273_WriteManualSamples(t *testing.T) {
	out := os.Getenv("HWPX273_OUT")
	if out == "" {
		t.Skip("HWPX273_OUT 없음")
	}
	_ = os.MkdirAll(out, 0o755)
	for name, setup := range map[string]func(*linkEnv){
		"1_연결없음_계정이름":      func(e *linkEnv) {},
		"2_연결_둘다없음_연결사용자이름": func(e *linkEnv) { e.link(t, e.real) },
		"3_연결_연결사용자사인":     func(e *linkEnv) { e.link(t, e.real); e.sign(t, e.real) },
		"4_연결_계정사인우선":      func(e *linkEnv) { e.link(t, e.real); e.sign(t, e.head); e.sign(t, e.real) },
	} {
		e := setupLink273(t)
		setup(e)
		id := e.approved(t)
		doc, _, err := e.svc.FillHWPX(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, name+".hwpx"), doc, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
