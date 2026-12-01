package handler

import (
	"net/http"
	"strings"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-257: 새 업무 등록 공통 3블록(연결 대상 · 업무 구성 · 공동 작업)의 서버 처리.
// 요청 필드: link_target(+project_id/activity_kind) · compose_kind(single|subs|sites) · period_mode(day|multi)
//           sub_name[] · load_pct[] · sub_to[] · auto_load · site_id[] · assign_*[](사이트 배정) · collab · collab_scope · collab_member[]

const ctxComposeSpec = "wb_compose_spec"

// composeKindsAllowed 유형별로 허용하는 업무 구성(§2-2). 접수·점검의 대상은 접수 카드·방문 슬롯이 정해 두므로 사이트 구성은 없다.
func composeKindsAllowed(workType string) map[string]bool {
	switch workType {
	case model.WBWorkAS, model.WBWorkMaintenance, model.WBWorkSales:
		return map[string]bool{repository.ComposeSingle: true, repository.ComposeSubs: true}
	}
	return map[string]bool{repository.ComposeSingle: true, repository.ComposeSubs: true, repository.ComposeSites: true}
}

func badRequest(msg string) error { return echo.NewHTTPError(http.StatusBadRequest, msg) }

// validateCommonLink 연결 대상을 모든 유형에서 같은 규칙(사업 ↔ 업무 구분 하나만)으로 검사한다.
// 접수·방문에 사업이 이미 있으면(잠금) 요청 값은 무시한다.
func (h *WorkboardHandler) validateCommonLink(c echo.Context, workType string) error {
	lt := strings.TrimSpace(c.FormValue("link_target"))
	if lt == "" {
		return nil
	}
	if workType == model.WBWorkAS || workType == model.WBWorkMaintenance {
		if h.repo.SourceProjectID(workType, strings.TrimSpace(c.FormValue("source_id"))) != "" {
			return nil // 원본의 사업이 정본이다(95-229). 요청값은 쓰지 않는다.
		}
	}
	kind, posted := activityKindPosted(c)
	hasKind := posted && kind != ""
	if hasKind {
		if !model.IsWeeklyActivityKind(kind) {
			return badRequest("알 수 없는 업무 구분입니다")
		}
		if !model.IsWeeklyActivitySelectable(kind) {
			return badRequest("사용하지 않는 업무 구분입니다")
		}
	}
	pid := strings.TrimSpace(c.FormValue("project_id"))
	switch lt {
	case "project":
		if hasKind {
			return badRequest("사업과 업무 구분은 함께 지정할 수 없습니다")
		}
		if pid == "" && c.FormValue("project_match_pending") != "1" {
			return badRequest("사업을 선택하세요")
		}
	case "category":
		if pid != "" {
			return badRequest("사업과 업무 구분은 함께 지정할 수 없습니다")
		}
		if !hasKind {
			return badRequest("업무 구분을 선택하세요")
		}
	case "later":
		if pid != "" || hasKind {
			return badRequest("「나중에 지정」은 사업·업무 구분을 비워 둔 채 저장합니다")
		}
	default:
		return badRequest("연결 대상이 올바르지 않습니다")
	}
	return h.assertProjectLinkable(c, pid)
}

// prepareCompose 공통 필드를 읽고 저장 전에 모두 검사한다(쓰기 없음). 통과하면 구성 값을 요청 컨텍스트에 둔다.
// 이 값을 보내지 않는 옛 요청·연동은 종전 경로 그대로 처리된다.
func (h *WorkboardHandler) prepareCompose(c echo.Context) error {
	_ = c.Request().ParseForm()
	form := c.Request().Form
	workType := strings.TrimSpace(c.FormValue("work_type"))
	if workType == model.WBWorkSupport {
		workType = model.WBWorkAdmin
	}
	if err := h.validateCommonLink(c, workType); err != nil {
		return err
	}
	// 기간: 하루면 종료일을 시작일로 맞추고, 여러 날이면 종료일이 시작일 이후여야 한다.
	switch strings.TrimSpace(c.FormValue("period_mode")) {
	case "day":
		form.Set("due_date", form.Get("work_date"))
	case "multi":
		w, d := strings.TrimSpace(form.Get("work_date")), strings.TrimSpace(form.Get("due_date"))
		if d == "" {
			return badRequest("여러 날 업무는 종료일을 입력하세요")
		}
		if w != "" && d < w {
			return badRequest("종료일은 시작일 이후여야 합니다")
		}
	case "":
	default:
		return badRequest("기간 구분이 올바르지 않습니다")
	}
	kind := strings.TrimSpace(c.FormValue("compose_kind"))
	collabOn := strings.TrimSpace(c.FormValue("collab")) == "1"
	if kind == "" && !collabOn {
		return nil // 옛 요청: 종전 경로
	}
	if kind == "" {
		kind = repository.ComposeSingle
	}
	if !composeKindsAllowed(workType)[kind] {
		return badRequest("이 업무 유형에서는 선택할 수 없는 업무 구성입니다")
	}
	spec := &repository.ComposeSpec{Kind: kind, ActorUserID: strings.TrimSpace(currentUserID(c)), ActorName: strings.TrimSpace(ctxString(c, "user_name"))}
	if collabOn {
		spec.CollabScope = strings.TrimSpace(c.FormValue("collab_scope"))
		if spec.CollabScope == "" {
			spec.CollabScope = repository.CollabOrg
		}
		spec.CollabUsers = form["collab_member"]
	}
	switch kind {
	case repository.ComposeSubs:
		names, loads, tos := form["sub_name"], form["load_pct"], form["sub_to"]
		spec.AutoLoad = strings.TrimSpace(c.FormValue("auto_load")) == "1"
		for i, n := range names {
			sub := repository.ComposeSub{Name: n}
			if i < len(tos) {
				sub.ToUserID = strings.TrimSpace(tos[i])
			}
			if i < len(loads) {
				v, err := repository.ParseLoad(loads[i])
				if err != nil {
					return badRequest(err.Error())
				}
				sub.Load = v
			}
			spec.Subs = append(spec.Subs, sub)
		}
	case repository.ComposeSites:
		spec.SiteIDs = form["site_id"]
		types, targets, tos := form["assign_type"], form["assign_target"], form["assign_to"]
		for i := range tos {
			if i < len(types) && i < len(targets) && types[i] == repository.AssignTargetSite && strings.TrimSpace(tos[i]) != "" {
				spec.SiteAssigns = append(spec.SiteAssigns, repository.ComposeSiteAssign{CustomerID: strings.TrimSpace(targets[i]), ToUserID: strings.TrimSpace(tos[i])})
			}
		}
	}
	// 사업이 정해진 뒤의 검사(사이트가 사업 소속인지 등)는 저장 직전에 한 번 더 한다. 여기서는 이른 거절을 위해 같은 검사를 한다.
	probe := &model.WorkTask{ProjectID: strings.TrimSpace(c.FormValue("project_id"))}
	if err := h.repo.ValidateCompose(probe, spec); err != nil {
		return badRequest(err.Error())
	}
	c.Set(ctxComposeSpec, spec)
	return nil
}

// composeSpecOf 요청에서 구성 값을 꺼낸다. 없으면 nil.
func composeSpecOf(c echo.Context) *repository.ComposeSpec {
	s, _ := c.Get(ctxComposeSpec).(*repository.ComposeSpec)
	return s
}

// createTaskCommon 구성이 있으면 한 트랜잭션으로, 없으면 종전대로 업무를 저장한다.
func (h *WorkboardHandler) createTaskCommon(c echo.Context, t *model.WorkTask) error {
	spec := composeSpecOf(c)
	if spec == nil || !spec.Needed() {
		return h.repo.CreateTask(t)
	}
	if _, err := h.repo.CreateTaskComposite(t, spec); err != nil {
		return badRequest(err.Error())
	}
	c.Set("wb_compose_done", true) // 공동 작업·배정은 이미 저장됐다. 종전 후처리는 건너뛴다.
	return nil
}

func composeDone(c echo.Context) bool {
	v, _ := c.Get("wb_compose_done").(bool)
	return v
}

// applyLinkAfterSourceCreate 접수·방문 업무에 연결 대상을 반영한다. 원본에 사업이 이미 있으면 아무것도 하지 않는다(잠금).
// 실패하면 방금 만든 업무를 되돌려 부분 저장이 남지 않게 한다.
func (h *WorkboardHandler) applyLinkAfterSourceCreate(c echo.Context, t *model.WorkTask) error {
	lt := strings.TrimSpace(c.FormValue("link_target"))
	if lt == "" || t == nil || strings.TrimSpace(t.TaskID) == "" {
		return nil
	}
	fail := func(err error) error {
		h.repo.DeleteTaskTree(t.TaskID, "등록 도중 연결 대상 저장 실패: 되돌림")
		return err
	}
	if src := h.repo.SourceProjectID(t.WorkType, t.SourceID); src != "" {
		// 잠금: 원본의 사업을 업무에 복사한다(요청이 보낸 사업·구분은 쓰지 않는다).
		if _, _, err := h.repo.SetTaskProject(t.OrgID, t.TaskID, src); err != nil {
			return fail(err)
		}
		return nil
	}
	switch lt {
	case "project":
		if pid := strings.TrimSpace(c.FormValue("project_id")); pid != "" {
			if _, _, err := h.repo.SetTaskProject(t.OrgID, t.TaskID, pid); err != nil {
				return fail(err)
			}
		}
	case "category":
		kind, _ := activityKindPosted(c)
		if _, _, err := h.repo.SetTaskActivity(t.OrgID, t.TaskID, kind); err != nil {
			return fail(err)
		}
	}
	return nil
}

// SourceProject GET /workboard/source-project?kind=as|maintenance&id= — 접수·방문 원본의 사업(연결 대상 잠금용).
func (h *WorkboardHandler) SourceProject(c echo.Context) error {
	if !canWriteWorkboard(c) || currentRole(c) == model.RoleCLevel || isReadOnly(c) {
		return echo.ErrForbidden
	}
	kind := strings.TrimSpace(c.QueryParam("kind"))
	if kind != model.WBWorkAS && kind != model.WBWorkMaintenance {
		return badRequest("업무 유형이 올바르지 않습니다")
	}
	pid := h.repo.SourceProjectID(kind, strings.TrimSpace(c.QueryParam("id")))
	name := ""
	if pid != "" {
		name = h.repo.WorkProjectName(pid)
	}
	return c.JSON(http.StatusOK, map[string]string{"project_id": pid, "project_name": name})
}
