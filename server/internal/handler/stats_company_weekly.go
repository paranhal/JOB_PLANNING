package handler

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"customer-support/internal/auditlog"
	"customer-support/internal/model"
	"customer-support/internal/repository"
)

type companyWeeklyDownload struct {
	Data      []byte
	ASCIIName string
	UTF8Name  string
	OrgID     string
	Expires   time.Time
}

var companyWeeklyOut = struct {
	sync.Mutex
	items map[string]companyWeeklyDownload
}{items: map[string]companyWeeklyDownload{}}

func invalidateCompanyWeeklyDownloads() {
	companyWeeklyOut.Lock()
	defer companyWeeklyOut.Unlock()
	companyWeeklyOut.items = map[string]companyWeeklyDownload{}
}

func putCompanyWeeklyDownload(item companyWeeklyDownload) string {
	companyWeeklyOut.Lock()
	defer companyWeeklyOut.Unlock()
	now := time.Now()
	for k, v := range companyWeeklyOut.items {
		if now.After(v.Expires) {
			delete(companyWeeklyOut.items, k)
		}
	}
	token := uuid.NewString()
	item.Expires = now.Add(5 * time.Minute)
	companyWeeklyOut.items[token] = item
	return token
}

func peekCompanyWeeklyDownload(token string) (companyWeeklyDownload, bool) {
	companyWeeklyOut.Lock()
	defer companyWeeklyOut.Unlock()
	item, ok := companyWeeklyOut.items[token]
	if !ok || time.Now().After(item.Expires) {
		if ok {
			delete(companyWeeklyOut.items, token)
		}
		return companyWeeklyDownload{}, false
	}
	return item, true
}

func takeCompanyWeeklyDownload(token string) (companyWeeklyDownload, bool) {
	companyWeeklyOut.Lock()
	defer companyWeeklyOut.Unlock()
	item, ok := companyWeeklyOut.items[token]
	if !ok || time.Now().After(item.Expires) {
		delete(companyWeeklyOut.items, token)
		return companyWeeklyDownload{}, false
	}
	delete(companyWeeklyOut.items, token)
	return item, true
}

// CreateCompanyWeekly 전사 주간업무보고 시트 생성. §16.6.2 · §16.6.11 · §16.6.12
func (h *StatsHandler) CreateCompanyWeekly(c echo.Context) error {
	if !canWriteCompanyWeekly(c) {
		return echo.ErrForbidden
	}
	orgID, err := resolveInsertOrg(c)
	if err != nil {
		return echo.NewHTTPError(http.StatusForbidden, errNeedInsertOrg)
	}
	now := time.Now()
	anchor := reportMeetingMonday(now)
	if t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(c.FormValue("company_date")), now.Location()); err == nil {
		anchor = t
	}
	draft, err := h.repo.BuildCompanyWeeklyDraftOrg(anchor, orgID)
	if err != nil {
		return err
	}
	if saved, _ := h.repo.GetCompanyWeeklyReport(orgID, draft.Period.Anchor); saved.ReportID != "" &&
		repository.ParseCompanyWeeklyDoc(saved.ContentJSON).ActualMatches(draft.Period.PrevFrom) {
		draft.Rows = repository.ApplyCompanyWeeklySaved(draft.Rows, repository.ParseCompanyWeeklyContent(saved.ContentJSON))
	}
	sheetName := strings.TrimSpace(c.FormValue("sheet_name"))
	if sheetName == "" {
		sheetName = draft.Period.SheetNameDefault
	}
	draft.Rows = applyCompanyWeeklyFormEdits(draft.Rows, c.FormValue)
	savedDoc := repository.ParseCompanyWeeklyDoc("")
	if saved, err := h.repo.GetCompanyWeeklyReport(orgID, draft.Period.Anchor); err == nil {
		savedDoc = repository.ParseCompanyWeeklyDoc(saved.ContentJSON)
	}
	savedDoc.Rows = repository.ParseCompanyWeeklyContent(repository.EncodeCompanyWeeklyContent(draft.Rows))
	if err := h.repo.UpsertCompanyWeeklyReport(orgID, draft.Period.Anchor, sheetName,
		repository.EncodeCompanyWeeklyDoc(savedDoc), ctxString(c, "user_name"), repository.CompanyWeeklyUpsertSave); err != nil {
		return err
	}
	if saved, err := h.repo.GetCompanyWeeklyReport(orgID, draft.Period.Anchor); err == nil {
		draft.ReportStatus = saved.Status
	}
	accessLog(c, auditlog.Record{
		Action:      auditlog.ActionUpdate,
		TargetTable: "company_weekly_report",
		TargetID:    orgID + ":" + draft.Period.Anchor,
		SubjectType: "report",
		SubjectID:   draft.Period.Anchor,
		Reason:      "전사 주간업무보고 편집 저장",
		Result:      auditlog.ResultOK,
	})

	src, uploadName, err := readCompanyWeeklyUpload(c)
	if err != nil {
		return c.Render(http.StatusBadRequest, "stats/company_weekly_result.html", h.withWeeklyPickers(c, companyWeeklyResultData(c, draft, sheetName, "", nil, err.Error())))
	}

	orgShort, _ := h.repo.OrgShortAndName(orgID)
	result, err := buildCompanyWeeklyWorkbook(companyWeeklyBuildInput{
		Source:    src,
		SheetName: sheetName,
		Period:    draft.Period,
		Rows:      draft.Rows,
		OrgShort:  orgShort,
	})
	src = nil
	if err != nil {
		accessLog(c, auditlog.Record{
			Action:      auditlog.ActionDownload,
			TargetTable: "company_weekly_report",
			TargetID:    sheetName,
			SubjectType: "report",
			SubjectID:   draft.Period.Anchor,
			SubjectName: uploadName,
			Detail:      err.Error(),
			Reason:      "전사 주간업무보고 시트 생성",
			Result:      auditlog.ResultDeny,
		})
		return c.Render(http.StatusBadRequest, "stats/company_weekly_result.html", h.withWeeklyPickers(c, companyWeeklyResultData(c, draft, sheetName, "", nil, err.Error())))
	}

	token := putCompanyWeeklyDownload(companyWeeklyDownload{
		Data:      result.Data,
		ASCIIName: result.ASCIIName,
		UTF8Name:  result.UTF8Name,
		OrgID:     orgID,
	})
	persistCompanyWeeklyFile(h.dataDir, token, companyWeeklyDownload{
		Data: result.Data, ASCIIName: result.ASCIIName, UTF8Name: result.UTF8Name, OrgID: orgID,
	})
	accessLog(c, auditlog.Record{
		Action:      auditlog.ActionDownload,
		TargetTable: "company_weekly_report",
		TargetID:    sheetName,
		SubjectType: "report",
		SubjectID:   draft.Period.Anchor,
		SubjectName: result.UTF8Name,
		Detail:      companyWeeklyAuditDetail(result, uploadName),
		Reason:      "전사 주간업무보고 시트 생성",
		Result:      auditlog.ResultOK,
	})
	return c.Render(http.StatusOK, "stats/company_weekly_result.html", h.withWeeklyPickers(c, companyWeeklyResultData(c, draft, sheetName, token, &result, "")))
}

func (h *StatsHandler) ConfirmCompanyWeekly(c echo.Context) error {
	if !canWriteCompanyWeekly(c) {
		return echo.ErrForbidden
	}
	orgID, err := resolveInsertOrg(c)
	if err != nil {
		return echo.ErrForbidden
	}
	unconfirm := c.FormValue("unconfirm") == "1"
	now := time.Now()
	anchor := reportMeetingMonday(now)
	if t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(c.FormValue("company_date")), now.Location()); err == nil {
		anchor = t
	}
	p := repository.CompanyWeeklyPeriod(anchor)
	saved, _ := h.repo.GetCompanyWeeklyReport(orgID, p.Anchor)
	mode := repository.CompanyWeeklyUpsertConfirm
	reason := "전사 주간업무보고 확인 완료"
	if unconfirm {
		mode = repository.CompanyWeeklyUpsertUnconfirm
		reason = "전사 주간업무보고 확인 취소"
	}
	sheet := strings.TrimSpace(c.FormValue("sheet_name"))
	if sheet == "" {
		sheet = saved.SheetName
	}
	if err := h.repo.UpsertCompanyWeeklyReport(orgID, p.Anchor, sheet, saved.ContentJSON, ctxString(c, "user_name"), mode); err != nil {
		return err
	}
	accessLog(c, auditlog.Record{
		Action:      auditlog.ActionUpdate,
		TargetTable: "company_weekly_report",
		TargetID:    orgID + ":" + p.Anchor,
		SubjectType: "report",
		SubjectID:   p.Anchor,
		Reason:      reason,
		Result:      auditlog.ResultOK,
	})
	return c.Redirect(http.StatusSeeOther, "/stats/reports?company_date="+p.Anchor)
}

// DownloadCompanyWeekly 생성 결과 한 번만 내려받는다. 업로드 원본은 보관하지 않는다. §16.6.2
func (h *StatsHandler) DownloadCompanyWeekly(c echo.Context) error {
	if !canWriteCompanyWeekly(c) {
		return echo.ErrForbidden
	}
	orgID, err := resolveInsertOrg(c)
	if err != nil {
		return echo.ErrForbidden
	}
	token := strings.TrimSpace(c.QueryParam("token"))
	item, fromMem := peekCompanyWeeklyDownload(token)
	ok := fromMem
	if !ok {
		item, ok = loadCompanyWeeklyFile(h.dataDir, token)
	}
	if !ok {
		return c.Render(http.StatusGone, "stats/company_weekly_result.html", map[string]interface{}{
			"Title":  "보고서",
			"Active": NavStatsReports,
			"Error":  "내려받기 기한이 지났습니다. 확인 > 보고서에서 다시 생성하세요.",
		})
	}
	if item.OrgID != "" && item.OrgID != orgID {
		return echo.ErrForbidden
	}
	if fromMem {
		takeCompanyWeeklyDownload(token)
	}
	accessLog(c, auditlog.Record{
		Action:      auditlog.ActionDownload,
		TargetTable: "company_weekly_report",
		TargetID:    item.UTF8Name,
		SubjectType: "report",
		Reason:      "전사 주간업무보고 내려받기",
		Result:      auditlog.ResultOK,
	})
	return writeExcelFile(c, item.Data, item.ASCIIName, item.UTF8Name)
}

func readCompanyWeeklyUpload(c echo.Context) ([]byte, string, error) {
	fh, err := c.FormFile("file")
	if err != nil || fh == nil {
		return nil, "", fmt.Errorf("회사 주간업무보고 xlsx를 선택하세요")
	}
	if fh.Size > companyWeeklyMaxUpload {
		return nil, fh.Filename, fmt.Errorf("파일이 너무 큽니다 (최대 20MB)")
	}
	src, err := fh.Open()
	if err != nil {
		return nil, fh.Filename, fmt.Errorf("업로드 파일을 읽을 수 없습니다")
	}
	defer src.Close()
	data, err := io.ReadAll(io.LimitReader(src, companyWeeklyMaxUpload+1))
	if err != nil {
		return nil, fh.Filename, fmt.Errorf("업로드 파일을 읽을 수 없습니다")
	}
	if int64(len(data)) > companyWeeklyMaxUpload {
		return nil, fh.Filename, fmt.Errorf("파일이 너무 큽니다 (최대 20MB)")
	}
	if !strings.HasSuffix(strings.ToLower(fh.Filename), ".xlsx") {
		return nil, fh.Filename, fmt.Errorf("xlsx 파일만 올릴 수 있습니다")
	}
	return data, fh.Filename, nil
}

func companyWeeklyAuditDetail(r companyWeeklyBuildResult, uploadName string) string {
	mode := "시트추가"
	if r.Mode != companyWeeklyModeSheetAdd {
		mode = "한장짜리"
	}
	name := strings.TrimSpace(uploadName)
	if name == "" {
		name = "-"
	}
	return fmt.Sprintf("mode=%s sheets=%d formulas=%d upload=%s", mode, r.KeptSheets, r.KeptFormulas, name)
}

func (h *StatsHandler) withWeeklyPickers(c echo.Context, data map[string]interface{}) map[string]interface{} {
	if data == nil {
		data = map[string]interface{}{}
	}
	org := currentOrg(c)
	if org != "" && org != repository.OrgAll && h != nil && h.repo != nil {
		ps, _ := h.repo.ListWeeklyModalProjects(org)
		data["WeeklyProjects"] = ps
		data["WeeklyAssignees"] = listAssignableForPicker(h.userRepo, c)
	}
	return data
}

func companyWeeklyResultData(c echo.Context, draft model.CompanyWeeklyDraft, sheetName, token string, result *companyWeeklyBuildResult, errMsg string) map[string]interface{} {
	orgName := currentOrgName(c)
	from, to := companyWeeklyFirstRow, companyWeeklyFirstRow
	if n := len(draft.Rows); n > 0 {
		to = companyWeeklyFirstRow + n - 1
	}
	org := currentOrg(c)
	data := map[string]interface{}{
		"Title":                 "보고서",
		"Active":                NavStatsReports,
		"CompanyWeekly":         draft,
		"CompanySheetName":      sheetName,
		"DownloadToken":         token,
		"Error":                 errMsg,
		"OrgName":               orgName,
		"RowFrom":               from,
		"RowTo":                 to,
		"CanWriteCompanyWeekly": canWriteCompanyWeekly(c),
		"ViewOrgID":             org,
		"CompanyDate":           draft.Period.Anchor,
		"FlashOK":               c.QueryParam("ok"),
		"FlashErr":              c.QueryParam("err"),
		"NeedRow":               c.QueryParam("need_row"),
	}
	if result != nil {
		data["BuildMode"] = result.Mode
		data["OrigSheets"] = result.OrigSheets
		data["KeptSheets"] = result.KeptSheets
		data["KeptFormulas"] = result.KeptFormulas
		data["FallbackReason"] = result.FallbackReason
		data["DownloadName"] = result.UTF8Name
		data["SheetAdded"] = result.Mode == companyWeeklyModeSheetAdd
	}
	return data
}

func companyWeeklyPersistDir(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "data"
	}
	return filepath.Join(dataDir, "uploads", "company_weekly")
}

func persistCompanyWeeklyFile(dataDir, token string, item companyWeeklyDownload) {
	token = strings.TrimSpace(token)
	if token == "" || len(item.Data) == 0 {
		return
	}
	dir := companyWeeklyPersistDir(dataDir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		log.Printf("company weekly persist mkdir: %v", err)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, token+".xlsx"), item.Data, 0644); err != nil {
		log.Printf("company weekly persist xlsx: %v", err)
		return
	}
	meta, _ := json.Marshal(map[string]string{"ascii": item.ASCIIName, "utf8": item.UTF8Name, "org": item.OrgID})
	_ = os.WriteFile(filepath.Join(dir, token+".json"), meta, 0644)
}

func loadCompanyWeeklyFile(dataDir, token string) (companyWeeklyDownload, bool) {
	token = strings.TrimSpace(token)
	if token == "" || strings.ContainsAny(token, `/\`) {
		return companyWeeklyDownload{}, false
	}
	path := filepath.Join(companyWeeklyPersistDir(dataDir), token+".xlsx")
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return companyWeeklyDownload{}, false
	}
	item := companyWeeklyDownload{Data: data, ASCIIName: "company-weekly.xlsx", UTF8Name: "전사주간업무보고.xlsx"}
	if raw, err := os.ReadFile(filepath.Join(companyWeeklyPersistDir(dataDir), token+".json")); err == nil {
		var meta map[string]string
		if json.Unmarshal(raw, &meta) == nil {
			if meta["ascii"] != "" {
				item.ASCIIName = meta["ascii"]
			}
			if meta["utf8"] != "" {
				item.UTF8Name = meta["utf8"]
			}
			item.OrgID = meta["org"]
		}
	}
	return item, true
}
