package approval

import (
	"testing"

	"customer-support/internal/model"
)

// 95-233: 근태허가원 결재자는 「조직 접두어+admin」 아이디의 조직관리자만 인정한다. 다른 문서는 기존 규칙 유지.
func TestLeaveApproverRequiresOrgAdminLoginID(t *testing.T) {
	e, _, head, staff, _ := testEngine(t) // head 아이디 「admin」, 접두어 ''
	if got, _ := e.LeaveApprover("O01"); got != head {
		t.Fatalf("admin 아이디는 인정 %q", got)
	}
	// 접두어 md → 「admin」은 불인정, 「md_admin」·「mdadmin」은 인정
	_, _ = e.DB.Exec(`UPDATE orgs SET admin_login_prefix='md' WHERE org_id='O01'`)
	if got, _ := e.LeaveApprover("O01"); got != "" {
		t.Fatalf("접두어가 다르면 불인정 %q", got)
	}
	_, _ = e.DB.Exec(`UPDATE users SET username='md_admin' WHERE user_id=?`, head)
	if got, _ := e.LeaveApprover("O01"); got != head {
		t.Fatalf("md_admin 인정 %q", got)
	}
	_, _ = e.DB.Exec(`UPDATE users SET username='MDadmin' WHERE user_id=?`, head)
	if got, _ := e.LeaveApprover("O01"); got != head {
		t.Fatalf("대소문자 무시 %q", got)
	}
	// 접두어 미지정(NULL) → 결재자 없음, 근태허가원 상신 불가, 다른 문서는 기존 규칙대로 상신 가능
	_, _ = e.DB.Exec(`UPDATE orgs SET admin_login_prefix=NULL WHERE org_id='O01'`)
	if got, _ := e.LeaveApprover("O01"); got != "" {
		t.Fatalf("접두어 미지정 %q", got)
	}
	id, _ := e.CreateDraft("O01", DocLeave, "L9", staff, "휴가")
	if err := e.Submit(actor(staff, "O01", model.RoleTech), id); err == nil {
		t.Fatal("조직관리자 아이디 규칙을 못 맞췄는데 근태허가원이 상신됐다")
	}
	if got, _ := e.OrgApprover("O01"); got != head {
		t.Fatalf("다른 문서 결재자 규칙은 그대로여야 한다 %q", got)
	}
}
