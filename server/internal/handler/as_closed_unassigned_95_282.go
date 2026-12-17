package handler

import (
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/xuri/excelize/v2"
)

// ClosedUnassigned 95-282: 완료·종료·취소인데 담당자가 빈 AS 목록과 보정 제안. 화면·엑셀은 읽기 전용이며 데이터를 고치지 않는다.
func (h *ASHandler) ClosedUnassigned(c echo.Context) error {
	if !requiresAssigneeChoice(c) && !isAdminRole(c) {
		return echo.ErrForbidden
	}
	rows, err := h.repo.ListClosedWithoutAssignee(scopeOrgForRead(c))
	if err != nil {
		return err
	}
	if strings.TrimSpace(c.QueryParam("format")) == "xlsx" {
		f := excelize.NewFile()
		sheet := "담당자 빈 AS"
		_ = f.SetSheetName("Sheet1", sheet)
		head := []string{"접수번호", "고객/기관", "상태", "접수일", "완료일시", "접수자", "마지막 조치 작업자", "제안 담당자", "데이터 출처"}
		for i, hd := range head {
			cell, _ := excelize.CoordinatesToCellName(i+1, 1)
			_ = f.SetCellValue(sheet, cell, hd)
		}
		for r, x := range rows {
			vals := []interface{}{x.ASNumber, x.OrgName, x.Status, x.CreatedAt, x.CompletedAt, x.ReceivedBy, x.LastWorker, x.Suggested, x.Origin}
			for i, v := range vals {
				cell, _ := excelize.CoordinatesToCellName(i+1, r+2)
				_ = f.SetCellValue(sheet, cell, v)
			}
		}
		buf, err := f.WriteToBuffer()
		if err != nil {
			return err
		}
		day := time.Now().Format("20060102")
		return writeExcelFile(c, buf.Bytes(), day+"_as_closed_unassigned.xlsx", day+"_담당자_빈_AS.xlsx")
	}
	return c.Render(http.StatusOK, "as/closed_unassigned.html", map[string]interface{}{
		"Title": "담당자 빈 완료 AS", "Active": NavAS, "Rows": rows,
	})
}
