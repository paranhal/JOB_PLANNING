package handler

import (
	"context"
	"strconv"
	"time"
	"net/http"
	"net/url"
	"strings"

	"github.com/labstack/echo/v4"

	"customer-support/internal/auditlog"
	"customer-support/internal/model"
	"customer-support/internal/repository"
	"customer-support/internal/service/leaveapp"
)

// 95-235: 결재 완료(승인)·취소 근태허가원 HWPX 보관 — 다운로드·문서함·재생성·백필.

// docScope 문서 열람 범위. all=전체, org!="" 면 그 조직, 둘 다 아니면 본인 것만.
func (h *LeaveHandler) docScope(c echo.Context) (all bool, org string) {
	if currentUserID(c) == "" {
		return false, ""
	}
	switch currentRole(c) {
	case model.RoleVisionAdmin:
		return true, ""
	case model.RoleOrgAdmin:
		o := currentOrg(c)
		if o == "" || o == repository.OrgAll {
			return false, ""
		}
		if hr := h.leaveHROrgID(); hr != "" && o == hr {
			return true, "" // 경영지원팀은 전 조직
		}
		return false, o
	}
	a := h.actor(c)
	if h.isOrgHead(a) && a.OrgID != "" {
		return false, a.OrgID
	}
	return false, ""
}

// canViewLeaveDoc 본인, 해당 조직의 책임자·조직관리자, 경영지원팀·vsadmin.
func (h *LeaveHandler) canViewLeaveDoc(c echo.Context, req *leaveapp.Request) bool {
	if req == nil || currentUserID(c) == "" {
		return false
	}
	if req.UserID == currentUserID(c) {
		return true
	}
	all, org := h.docScope(c)
	return all || (org != "" && org == req.OrgID)
}

// serveStoredDoc 은 Download 에서 호출한다: 보관본이 있으면 그것을, 없으면 지금처럼 즉시 생성해 내려준다.
func (h *LeaveHandler) serveStoredDoc(c echo.Context, req *leaveapp.Request, kind string) (bool, error) {
	d, err := h.svc.Doc(req.LeaveReqID, kind)
	if err != nil || d == nil || d.Status != "ok" {
		return false, nil
	}
	b, name, err := h.svc.ReadDoc(d)
	if err != nil {
		return false, err
	}
	c.Response().Header().Set("X-Leave-Doc", "stored")
	c.Response().Header().Set(echo.HeaderContentDisposition, `attachment; filename*=UTF-8''`+url.PathEscape(name))
	return true, c.Blob(http.StatusOK, "application/hwp+zip", b)
}

// canRegenerateDoc 실패 건 재생성: 조직관리자(해당 조직·경영지원팀)·vsadmin. 읽기 전용·대리 열람 불가.
func (h *LeaveHandler) canRegenerateDoc(c echo.Context, req *leaveapp.Request) bool {
	return h.canAdminCancel(c, req)
}

// DocRegenerate POST /leaves/:id/docs/regenerate
func (h *LeaveHandler) DocRegenerate(c echo.Context) error {
	req, err := h.svc.Get(c.Param("id"))
	if err != nil || req == nil {
		return echo.ErrNotFound
	}
	if !h.canRegenerateDoc(c, req) {
		return echo.ErrForbidden
	}
	kind := strings.TrimSpace(c.FormValue("kind"))
	if kind != leaveapp.DocApproved && kind != leaveapp.DocCancelled {
		kind = leaveapp.DocApproved
	}
	back := "/leaves/approved"
	if err := h.svc.RegenerateDoc(req.LeaveReqID, kind); err != nil {
		return c.Redirect(http.StatusSeeOther, back+"?err="+url.QueryEscape(err.Error()))
	}
	if d, _ := h.svc.Doc(req.LeaveReqID, kind); d != nil {
		_ = h.svc.GenerateDoc(d)
	}
	accessLog(c, auditlog.Record{
		Action: auditlog.ActionUpdate, Result: auditlog.ResultOK,
		TargetTable: "leave_documents", SubjectName: req.LeaveReqID,
		Detail: "근태허가원 보관 문서 재생성 " + req.DocNo + " (" + kind + ")",
	})
	return c.Redirect(http.StatusSeeOther, back+"?ok="+url.QueryEscape("다시 만들었습니다."))
}

// docRow 결재 완료 문서함 한 줄.
type docRow struct {
	LeaveReqID, DocNo, OrgName, Author, TypeLabel string
	Start, End                                    string
	ReqStatus                                     string
	Kind, KindLabel                               string
	DocStatus, DocStatusLabel, DocError           string
	Attempts                                      int
	QueuedAt, GeneratedAt                         string
	Size                                          int64
	CanRegen                                      bool
}

// ApprovedBox GET /leaves/approved — 결재 완료 문서함.
func (h *LeaveHandler) ApprovedBox(c echo.Context) error {
	if err := h.requireLeave(c); err != nil {
		return err
	}
	all, org := h.docScope(c)
	q := strings.TrimSpace(c.QueryParam("q"))
	kind := strings.TrimSpace(c.QueryParam("kind"))
	status := strings.TrimSpace(c.QueryParam("status"))
	from := strings.TrimSpace(c.QueryParam("from"))
	to := strings.TrimSpace(c.QueryParam("to"))
	typeKey := strings.TrimSpace(c.QueryParam("type"))
	orgQ := strings.TrimSpace(c.QueryParam("org"))

	where := []string{"1=1"}
	var args []interface{}
	switch {
	case all:
		if orgQ != "" {
			where = append(where, "r.org_id=?")
			args = append(args, orgQ)
		}
	case org != "":
		where = append(where, "(r.org_id=? OR r.user_id=?)")
		args = append(args, org, currentUserID(c))
	default:
		where = append(where, "r.user_id=?")
		args = append(args, currentUserID(c))
	}
	if kind == leaveapp.DocApproved || kind == leaveapp.DocCancelled {
		where = append(where, "d.kind=?")
		args = append(args, kind)
	}
	if status == "ok" || status == "failed" || status == "pending" {
		where = append(where, "d.status=?")
		args = append(args, status)
	}
	if from != "" {
		where = append(where, "r.end_date>=?")
		args = append(args, from)
	}
	if to != "" {
		where = append(where, "r.start_date<=?")
		args = append(args, to)
	}
	if typeKey != "" {
		where = append(where, "r.type_key=?")
		args = append(args, typeKey)
	}
	if q != "" {
		where = append(where, "(r.doc_no LIKE ? OR COALESCE(u.full_name,'') LIKE ? OR COALESCE(u.username,'') LIKE ?)")
		like := "%" + q + "%"
		args = append(args, like, like, like)
	}
	rows, err := h.svc.DB.Query(`SELECT r.leave_req_id, r.doc_no, COALESCE(o.org_name,''), COALESCE(NULLIF(TRIM(u.full_name),''), u.username, ''),
		r.type_key, r.start_date, r.end_date, r.status, r.org_id,
		d.kind, d.status, d.error, d.attempts, d.queued_at, d.generated_at, d.size
		FROM leave_documents d
		JOIN leave_requests r ON r.leave_req_id=d.leave_req_id
		LEFT JOIN users u ON u.user_id=r.user_id
		LEFT JOIN orgs o ON o.org_id=r.org_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY d.queued_at DESC, r.doc_no DESC LIMIT 300`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var out []docRow
	for rows.Next() {
		var r docRow
		var tk, orgID string
		if err := rows.Scan(&r.LeaveReqID, &r.DocNo, &r.OrgName, &r.Author, &tk, &r.Start, &r.End, &r.ReqStatus, &orgID,
			&r.Kind, &r.DocStatus, &r.DocError, &r.Attempts, &r.QueuedAt, &r.GeneratedAt, &r.Size); err != nil {
			return err
		}
		r.TypeLabel = typeLabel(tk)
		if r.Kind == leaveapp.DocCancelled {
			r.KindLabel = "취소본"
		} else {
			r.KindLabel = "승인본"
		}
		switch r.DocStatus {
		case "ok":
			r.DocStatusLabel = "보관됨"
		case "failed":
			r.DocStatusLabel = "실패"
		default:
			r.DocStatusLabel = "생성 중"
		}
		r.CanRegen = r.DocStatus == "failed" && h.canRegenerateDoc(c, &leaveapp.Request{OrgID: orgID})
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var orgs []struct{ ID, Name string }
	if all {
		if orows, err := h.svc.DB.Query(`SELECT org_id, org_name FROM orgs WHERE is_active=1 ORDER BY sort_order, org_name`); err == nil {
			for orows.Next() {
				var o struct{ ID, Name string }
				if orows.Scan(&o.ID, &o.Name) == nil {
					orgs = append(orgs, o)
				}
			}
			orows.Close()
		}
	}
	return c.Render(http.StatusOK, "leave/approved.html", map[string]interface{}{
		"Title": "결재 완료 문서함", "Active": NavLeaves,
		"Rows": out, "ShowOrg": all || org != "", "ShowOrgFilter": all, "Orgs": orgs,
		"Q": q, "Kind": kind, "Status": status, "From": from, "To": to, "Type": typeKey, "Org": orgQ,
		"CanBackfill": h.canBackfill(c),
		"OK":          strings.TrimSpace(c.QueryParam("ok")),
		"Error":       strings.TrimSpace(c.QueryParam("err")),
	})
}

// canBackfill 기존 문서 일괄 보관(백필): vsadmin·경영지원팀 관리자만.
func (h *LeaveHandler) canBackfill(c echo.Context) bool {
	if isReadOnly(c) || viewAsActive(c) {
		return false
	}
	all, _ := h.docScope(c)
	return all && isAdminRole(c)
}

type backfillItem struct {
	LeaveReqID, DocNo, Author, Start, End, Status string
	Kinds                                         []string
}

func (h *LeaveHandler) backfillTargets() ([]backfillItem, error) {
	rows, err := h.svc.DB.Query(`SELECT r.leave_req_id, r.doc_no, COALESCE(NULLIF(TRIM(u.full_name),''), u.username, ''),
		r.start_date, r.end_date, r.status,
		EXISTS(SELECT 1 FROM leave_documents d WHERE d.leave_req_id=r.leave_req_id AND d.kind='approved'),
		EXISTS(SELECT 1 FROM leave_documents d WHERE d.leave_req_id=r.leave_req_id AND d.kind='cancelled')
		FROM leave_requests r LEFT JOIN users u ON u.user_id=r.user_id
		WHERE r.status IN ('approved','cancelled') ORDER BY r.doc_no`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []backfillItem
	for rows.Next() {
		var it backfillItem
		var hasA, hasC int
		if err := rows.Scan(&it.LeaveReqID, &it.DocNo, &it.Author, &it.Start, &it.End, &it.Status, &hasA, &hasC); err != nil {
			return nil, err
		}
		if hasA == 0 {
			it.Kinds = append(it.Kinds, leaveapp.DocApproved)
		}
		if it.Status == "cancelled" && hasC == 0 {
			it.Kinds = append(it.Kinds, leaveapp.DocCancelled)
		}
		if len(it.Kinds) > 0 {
			out = append(out, it)
		}
	}
	return out, rows.Err()
}

// BackfillPreview GET /leaves/approved/backfill — 보관 기록이 없는 기존 승인·취소 문서 미리보기(적용 전).
func (h *LeaveHandler) BackfillPreview(c echo.Context) error {
	if err := h.requireLeave(c); err != nil {
		return err
	}
	if !h.canBackfill(c) {
		return echo.ErrForbidden
	}
	items, err := h.backfillTargets()
	if err != nil {
		return err
	}
	return c.Render(http.StatusOK, "leave/docs_backfill.html", map[string]interface{}{
		"Title": "기존 문서 보관(미리보기)", "Active": NavLeaves, "Items": items,
		"Error": strings.TrimSpace(c.QueryParam("err")),
	})
}

// BackfillApply POST /leaves/approved/backfill — 미리보기 대상에 대해 보관 대기를 만든다(생성은 백그라운드).
func (h *LeaveHandler) BackfillApply(c echo.Context) error {
	if err := h.requireLeave(c); err != nil {
		return err
	}
	if !h.canBackfill(c) {
		return echo.ErrForbidden
	}
	if c.FormValue("confirm") != "1" {
		return c.Redirect(http.StatusSeeOther, "/leaves/approved/backfill?err="+url.QueryEscape("확인란에 체크해야 적용할 수 있습니다"))
	}
	items, err := h.backfillTargets()
	if err != nil {
		return err
	}
	n := 0
	for _, it := range items {
		for _, k := range it.Kinds {
			if ok, err := h.svc.QueueDoc(it.LeaveReqID, k); err == nil && ok {
				n++
			}
		}
	}
	accessLog(c, auditlog.Record{
		Action: auditlog.ActionUpdate, Result: auditlog.ResultOK,
		TargetTable: "leave_documents", SubjectName: "backfill",
		Detail: "근태허가원 기존 문서 보관 대기 등록 " + strconv.Itoa(n) + "건",
	})
	return c.Redirect(http.StatusSeeOther, "/leaves/approved?ok="+url.QueryEscape(strconv.Itoa(n)+"건을 보관 대기로 등록했습니다. 잠시 후 생성됩니다."))
}

// StartDocWorker 보관 문서 생성 워커를 시작한다.
func (h *LeaveHandler) StartDocWorker() {
	if h == nil || h.svc == nil {
		return
	}
	h.svc.StartDocWorker(context.Background(), 15*time.Second)
}
