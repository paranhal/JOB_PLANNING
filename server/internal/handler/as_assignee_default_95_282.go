package handler

import (
	"log"
	"strings"

	"github.com/labstack/echo/v4"

	"customer-support/internal/auditlog"
	"customer-support/internal/model"
)

// 95-282: AS 접수가 담당자 없이 만들어지거나 담당자 없이 끝나는 길을 줄인다.
//
// 담당자 없는 생성 지점 정책
//
//	접수 저장(기술 역할)        자동 기본값 = 저장 사용자 (조직관리자·지원은 기존대로 선택 필수)
//	재접수(Reopen)              원본 담당자 → 없으면 저장 사용자
//	이관 후속 접수(follow-up)   원본 담당자 → 없으면 저장 사용자
//	조치 저장으로 완료·종료     담당자 비면 조치 작업자 → 없으면 저장 사용자(조직 밖이면 채우지 않고 경고 로그)
//	hold·partial·transfer       접수가 끝나지 않으므로 보정하지 않는다. 담당자 없으면 「미배정」 카드로 보여 배정을 유도한다
//	하부업무(as_work_items)·정기점검 방문·work_tasks  접수/계획의 담당자를 상속, 없으면 미배정 카드로 남는다(이 작업지시서는 코드 변경 없음)

// unassignedCreatePath 감사 로그에 남기는 생성 경로 이름.
const (
	unassignedPathReceipt  = "접수"
	unassignedPathReopen   = "재접수"
	unassignedPathFollowup = "이관후속"
)

// defaultAssigneeToSelf 담당자가 비어 있으면 저장 사용자로 채운다. 채웠으면 true.
// 사용자가 조직 안 담당자로 인정되지 않으면 채우지 않는다(경고 로그).
func (h *ASHandler) defaultAssigneeToSelf(c echo.Context, as *model.ASReceipt, orgID string) bool {
	if as == nil || assigneeFilled(as.AssignedTo, as.AssignedUserID, as.WorkGroupID) {
		return false
	}
	uid := strings.TrimSpace(currentUserID(c))
	name := strings.TrimSpace(ctxString(c, "user_name"))
	if uid == "" && name == "" {
		return false
	}
	if err := checkAssigneeInOrg(h.userRepo, orgID, name, uid, ""); err != nil {
		log.Printf("95-282: 기본 담당자를 채우지 못함(조직 밖): 접수=%s 사용자=%s", as.ASNumber, uid)
		return false
	}
	as.AssignedUserID = uid
	if n := resolvePersonLabel(h.userRepo, uid, name); n != "" {
		as.AssignedTo = n
	} else {
		as.AssignedTo = name
	}
	return true
}

// fillAssigneeOnClose 접수가 완료·종료가 되는 저장에서 담당자가 비어 있으면 조치 작업자(없으면 저장 사용자)로 채운다.
func (h *ASHandler) fillAssigneeOnClose(c echo.Context, as *model.ASReceipt, workerName string) bool {
	if as == nil || !model.IsASDoneStatus(as.Status) || assigneeFilled(as.AssignedTo, as.AssignedUserID, as.WorkGroupID) {
		return false
	}
	if w := strings.TrimSpace(workerName); w != "" {
		if err := checkAssigneeInOrg(h.userRepo, as.OrgID, w, "", ""); err == nil {
			as.AssignedTo = w
			if u := h.userRepo.FindAssignable(as.OrgID, w); u != nil {
				as.AssignedUserID = u.UserID
				if n := resolvePersonLabel(h.userRepo, u.UserID, w); n != "" {
					as.AssignedTo = n
				}
			}
			return true
		}
	}
	return h.defaultAssigneeToSelf(c, as, as.OrgID)
}

// logUnassignedCreated 담당자 없이 저장된 접수를 감사 로그에 남긴다(경로·접수번호).
func logUnassignedCreated(c echo.Context, path string, as *model.ASReceipt) {
	if as == nil || assigneeFilled(as.AssignedTo, as.AssignedUserID, as.WorkGroupID) {
		return
	}
	accessLog(c, auditlog.Record{
		Action: auditlog.ActionCreate, Result: auditlog.ResultOK,
		TargetTable: "as_receipts", TargetID: as.ASID, SubjectName: as.ASNumber,
		Detail: "미배정 생성: 경로=" + path + ", 접수번호=" + as.ASNumber,
	})
}
