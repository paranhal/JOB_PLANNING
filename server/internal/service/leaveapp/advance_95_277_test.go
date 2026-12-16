package leaveapp

import (
	"errors"
	"testing"
	"time"

	"customer-support/internal/model"
	"customer-support/internal/service/approval"
	"customer-support/internal/service/leavecalc"
)

// 95-277: 신청 시 잔여 부족 → 마이너스(선사용) 선택, 승인 시 선사용 기록, 취소 시 되돌림.
func Test95_277_SubmitAdvanceApproveCancel(t *testing.T) {
	svc, head, staff := testSvc(t)
	if err := svc.ledger().Enable(staff, "O01", ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.ledger().AddOpening(staff, "2026-01-01", "2026-12-31", 480, "1"); err != nil {
		t.Fatal(err)
	}
	a := approval.Actor{UserID: staff, OrgID: "O01", Role: model.RoleTech}
	in := Input{TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: "2026-08-10", EndDate: "2026-08-12", Reason: "선사용"}
	if _, err := svc.Submit(a, in); !errors.Is(err, leavecalc.ErrAbsenceConsent) {
		t.Fatalf("선택 없음은 기존 오류여야 한다: %v", err)
	}
	in.ShortageMode = "bogus"
	if _, err := svc.Submit(a, in); err == nil {
		t.Fatal("잘못된 방식 통과")
	}
	in.ShortageMode = "advance"
	id, err := svc.Submit(a, in)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := svc.Get(id)
	if got.ShortageMode != "advance" || got.AdvanceMinutes != 2*480 || got.AbsenceMinutes != 0 || got.DeductMinutes != 480 {
		t.Fatalf("plan %+v", got)
	}
	inbox, _ := svc.Eng.ListInbox("O01", head, "2026-08-07")
	if err := svc.Eng.Approve(approval.Actor{UserID: head, OrgID: "O01", Role: model.RoleOrgAdmin}, inbox[0].RequestID, "", ""); err != nil {
		t.Fatal(err)
	}
	if svc.ledger().AbsenceNet(id) != 0 {
		t.Fatal("선사용인데 결근 기록")
	}
	b, _ := svc.ledger().Balance(staff, "2026-08-07")
	if b.AvailableMinutes != -2*480 {
		t.Fatalf("remain %d", b.AvailableMinutes)
	}
	if err := svc.CancelApproved(id); err != nil {
		t.Fatal(err)
	}
	b, _ = svc.ledger().Balance(staff, "2026-08-07")
	if b.AvailableMinutes != 480 || b.AdvanceMinutes != 0 {
		t.Fatalf("cancel remain=%d adv=%d", b.AvailableMinutes, b.AdvanceMinutes)
	}
}

func Test95_277_AbsenceModeRegression(t *testing.T) {
	svc, _, staff := testSvc(t)
	if err := svc.ledger().Enable(staff, "O01", ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.ledger().AddOpening(staff, "2026-01-01", "2026-12-31", 480, "1"); err != nil {
		t.Fatal(err)
	}
	a := approval.Actor{UserID: staff, OrgID: "O01", Role: model.RoleTech}
	id, err := svc.Submit(a, Input{TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: "2026-08-10", EndDate: "2026-08-12", Reason: "결근", ShortageMode: "absence"})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := svc.Get(id)
	if got.AdvanceMinutes != 0 || got.AbsenceMinutes != 2*480 || !got.AbsenceConsent {
		t.Fatalf("%+v", got)
	}
}

func Test95_277_PreviewMessageBranches(t *testing.T) {
	svc, _, staff := testSvc(t)
	if err := svc.ledger().Enable(staff, "O01", ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.ledger().AddOpening(staff, "2026-01-01", "2026-12-31", 480, "1"); err != nil {
		t.Fatal(err)
	}
	in := Input{TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: "2026-08-10", EndDate: "2026-08-12"}
	pv, _ := svc.Preview(staff, in)
	if !pv.Shortage {
		t.Fatalf("%+v", pv)
	}
	in.ShortageMode = "advance"
	pv, _ = svc.Preview(staff, in)
	if pv.AfterLabel != "-2일" || pv.Message == "" || pv.Message == "부족한 2일은 결근 처리되어 급여에서 일당이 차감됩니다" {
		t.Fatalf("advance preview %+v", pv)
	}
	in.ShortageMode = "absence"
	pv, _ = svc.Preview(staff, in)
	if pv.AfterLabel != "0일" {
		t.Fatalf("absence preview %+v", pv)
	}
}

// 95-279: 선사용 문서 승인 직전 재계산 — 연속 승인·신청 후 잔여가 줄어든 경우에도 승인이 막히지 않는다.
func Test95_279_ConsecutiveAdvanceApprovalsNoError(t *testing.T) {
	svc, head, staff := testSvc(t)
	if err := svc.ledger().Enable(staff, "O01", ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.ledger().AddOpening(staff, "2026-01-01", "2026-12-31", 480, "1"); err != nil {
		t.Fatal(err)
	}
	a := approval.Actor{UserID: staff, OrgID: "O01", Role: model.RoleTech}
	ids := []string{}
	for _, d := range [][2]string{{"2026-08-10", "2026-08-12"}, {"2026-09-07", "2026-09-09"}} {
		id, err := svc.Submit(a, Input{TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: d[0], EndDate: d[1], Reason: "선사용", ShortageMode: "advance"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	inbox, _ := svc.Eng.ListInbox("O01", head, "2026-08-07")
	if len(inbox) < 2 {
		t.Fatalf("inbox %d", len(inbox))
	}
	for _, it := range inbox {
		if err := svc.Eng.Approve(approval.Actor{UserID: head, OrgID: "O01", Role: model.RoleOrgAdmin}, it.RequestID, "", ""); err != nil {
			t.Fatalf("연속 승인 실패: %v", err)
		}
	}
	b, _ := svc.ledger().Balance(staff, "2026-09-10")
	if b.AvailableMinutes != (1-6)*480 {
		t.Fatalf("remain %d", b.AvailableMinutes)
	}
}

func Test95_279_ApproveAfterBalanceDropped(t *testing.T) {
	svc, head, staff := testSvc(t)
	if err := svc.ledger().Enable(staff, "O01", ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.ledger().AddOpening(staff, "2026-01-01", "2026-12-31", 2*480, "1"); err != nil {
		t.Fatal(err)
	}
	a := approval.Actor{UserID: staff, OrgID: "O01", Role: model.RoleTech}
	id, err := svc.Submit(a, Input{TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: "2026-08-10", EndDate: "2026-08-12", Reason: "선사용", ShortageMode: "advance"})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := svc.Get(id)
	if got.DeductMinutes != 2*480 || got.AdvanceMinutes != 480 {
		t.Fatalf("plan %+v", got)
	}
	// 상신 뒤 관리자가 잔여를 모두 차감 → 승인 시 재계산되어 전부 선사용
	if err := svc.ledger().Adjust(staff, "admin", "정정", "", -2*480, ""); err != nil {
		t.Fatal(err)
	}
	inbox, _ := svc.Eng.ListInbox("O01", head, "2026-08-07")
	if err := svc.Eng.Approve(approval.Actor{UserID: head, OrgID: "O01", Role: model.RoleOrgAdmin}, inbox[0].RequestID, "", ""); err != nil {
		t.Fatalf("승인 실패: %v", err)
	}
	got, _ = svc.Get(id)
	if got.DeductMinutes != 0 || got.AdvanceMinutes != 3*480 {
		t.Fatalf("재계산 %+v", got)
	}
	b, _ := svc.ledger().Balance(staff, "2026-08-13")
	if b.AvailableMinutes != -3*480 {
		t.Fatalf("remain %d", b.AvailableMinutes)
	}
}

// 95-280: 결재 승인된 미래 휴가는 예정, 날짜가 지나면 사용, 취소하면 예정이 사라진다.
func Test95_280_ApprovedFutureLeaveIsScheduledThenUsedThenCancel(t *testing.T) {
	svc, head, staff := testSvc(t)
	svc.Now = func() time.Time { return time.Date(2026, 8, 7, 9, 0, 0, 0, time.UTC) }
	if err := svc.ledger().Enable(staff, "O01", ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.ledger().AddOpening(staff, "2026-01-01", "2026-12-31", 5*480, "1"); err != nil {
		t.Fatal(err)
	}
	a := approval.Actor{UserID: staff, OrgID: "O01", Role: model.RoleTech}
	id, err := svc.Submit(a, Input{TypeKey: leavecalc.TypeAnnual, PeriodMode: "days", StartDate: "2026-08-10", EndDate: "2026-08-11", Reason: "예정"})
	if err != nil {
		t.Fatal(err)
	}
	inbox, _ := svc.Eng.ListInbox("O01", head, "2026-08-07")
	if err := svc.Eng.Approve(approval.Actor{UserID: head, OrgID: "O01", Role: model.RoleOrgAdmin}, inbox[0].RequestID, "", ""); err != nil {
		t.Fatal(err)
	}
	b, _ := svc.ledger().Balance(staff, "2026-08-07")
	if b.ScheduledMinutes != 2*480 || b.UsedMinutes != 0 || b.RemainMinutes != 5*480 || b.AvailableMinutes != 3*480 {
		t.Fatalf("approved: %+v", b)
	}
	svc.Now = func() time.Time { return time.Date(2026, 8, 12, 9, 0, 0, 0, time.UTC) }
	b, _ = svc.ledger().Balance(staff, "2026-08-12")
	if b.ScheduledMinutes != 0 || b.UsedMinutes != 2*480 || b.RemainMinutes != 3*480 {
		t.Fatalf("elapsed: %+v", b)
	}
	svc.Now = func() time.Time { return time.Date(2026, 8, 7, 9, 0, 0, 0, time.UTC) }
	if err := svc.CancelApproved(id); err != nil {
		t.Fatal(err)
	}
	b, _ = svc.ledger().Balance(staff, "2026-08-07")
	if b.ScheduledMinutes != 0 || b.RemainMinutes != 5*480 || b.AvailableMinutes != 5*480 {
		t.Fatalf("cancelled: %+v", b)
	}
}
