package handler

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/labstack/echo/v4"
)

// 95-228: 주간 보고서 주차 이동 도구(관리자). 미리보기 → 선택 적용 → 되돌리기.
// 코드가 임의로 옮기지 않는다. 적용은 관리자가 고른 항목만.

var weeklyMoveActLabel = map[string]string{
	"move": "이동", "merge": "병합", "dup": "중복(옮길 것 없음)", "conflict": "충돌(이동 안 함)",
}

func (h *StatsHandler) WeeklyMovePage(c echo.Context) error {
	if !isAdminRole(c) {
		return echo.ErrForbidden
	}
	plan, err := h.repo.PlanWeeklyAnchorMoves()
	if err != nil {
		return err
	}
	batches, err := h.repo.ListWeeklyMoveBatches()
	if err != nil {
		return err
	}
	return c.Render(http.StatusOK, "admin/weekly_move.html", map[string]interface{}{
		"Title": "주간 보고서 주차 이동", "Active": NavSystem,
		"Plan": plan, "Batches": batches, "ActLabel": weeklyMoveActLabel,
		"FlashOK": c.QueryParam("ok"), "FlashErr": c.QueryParam("err"),
	})
}

func (h *StatsHandler) WeeklyMoveApply(c echo.Context) error {
	if !isAdminRole(c) {
		return echo.ErrForbidden
	}
	_ = c.Request().ParseForm()
	keys := c.Request().Form["key"]
	if len(keys) == 0 {
		return c.Redirect(http.StatusSeeOther, "/admin/weekly-move?err="+url.QueryEscape("옮길 항목을 선택하세요"))
	}
	by := strings.TrimSpace(ctxString(c, "user_name"))
	_, n, err := h.repo.ApplyWeeklyAnchorMoves(by, keys)
	if err != nil {
		return c.Redirect(http.StatusSeeOther, "/admin/weekly-move?err="+url.QueryEscape(err.Error()))
	}
	return c.Redirect(http.StatusSeeOther, "/admin/weekly-move?ok="+url.QueryEscape(fmt.Sprintf("%d건을 옮겼습니다. 아래 기록에서 되돌릴 수 있습니다.", n)))
}

func (h *StatsHandler) WeeklyMoveUndo(c echo.Context) error {
	if !isAdminRole(c) {
		return echo.ErrForbidden
	}
	done, skipped, err := h.repo.UndoWeeklyAnchorMoves(strings.TrimSpace(c.FormValue("batch")))
	if err != nil {
		return c.Redirect(http.StatusSeeOther, "/admin/weekly-move?err="+url.QueryEscape(err.Error()))
	}
	msg := fmt.Sprintf("%d건을 되돌렸습니다.", done)
	if skipped > 0 {
		msg += fmt.Sprintf(" 이동 뒤 다시 수정된 %d건은 덮어쓰지 않고 건너뛰었습니다.", skipped)
	}
	return c.Redirect(http.StatusSeeOther, "/admin/weekly-move?ok="+url.QueryEscape(msg))
}
