package leaveapp

import (
	"encoding/base64"
	"html/template"
	"os"
	"strings"
	"time"

	"customer-support/internal/model"
	"customer-support/internal/service/approval"
)

// StampCell 화면 결재란 한 칸. 처리 전·검토란은 Empty.
type StampCell struct {
	Label     string
	Name      string
	Mark      string
	NameClass string
	ImageSrc  template.URL
	HasImage  bool
	Empty     bool
	Tip       string
	ActedAt   string
}

func (s *Service) StampCells(req *Request) []StampCell {
	stamps, names, mark, authorAt, approveAt := s.leaveStamps(req)
	return []StampCell{
		withTip(stampCell("작성", stamps["작성사인"], names["작성사인"], "", authorAt), names["작성사인#tip"]),
		{Label: "검토", Empty: true},
		withTip(stampCell("승인", stamps["승인사인"], names["승인사인"], mark, approveAt), names["승인사인#tip"]),
	}
}

func stampCell(label string, png []byte, name, mark, actedAt string) StampCell {
	name = strings.TrimSpace(name)
	c := StampCell{Label: label, Name: name, Mark: mark, NameClass: model.StampNameClass(name), ActedAt: FormatStampDate(actedAt)}
	if name == "" && len(png) == 0 {
		c.Empty = true
		return c
	}
	markImg := model.SignatureOrName(png, name, "", "")
	if len(markImg.PNG) > 0 {
		c.HasImage = true
		c.ImageSrc = template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(markImg.PNG))
		c.Name = markImg.Name
		return c
	}
	c.Name = markImg.Name
	if c.Name != "" {
		c.Tip = "서명 미등록"
	} else {
		c.Empty = true
	}
	return c
}

func (s *Service) leaveStamps(req *Request) (map[string][]byte, map[string]string, string, string, string) {
	stamps := map[string][]byte{}
	names := map[string]string{}
	if req == nil {
		return stamps, names, "", "", ""
	}
	st := strings.TrimSpace(req.Status)
	if st == "" || st == "withdrawn" || st == "draft" {
		return stamps, names, "", "", ""
	}
	png, name, tip := s.resolveStampIdentity(req.UserID)
	if tip != "" {
		names["작성사인#tip"] = tip
	}
	if name == "" {
		name = strings.TrimSpace(req.AuthorName)
	}
	stamps["작성사인"] = png
	names["작성사인"] = name
	authorAt := strings.TrimSpace(req.CreatedAt)

	if strings.TrimSpace(req.ApprovalRequestID) == "" || s.Eng == nil {
		return stamps, names, "", authorAt, ""
	}
	ar, err := s.Eng.GetRequest(req.ApprovalRequestID)
	if err != nil {
		return stamps, names, "", authorAt, ""
	}
	if t := strings.TrimSpace(ar.SubmittedAt); t != "" {
		authorAt = t
	}
	if ar.Status != approval.StatusApproved {
		return stamps, names, "", authorAt, ""
	}
	approveMark := ""
	actorID := ""
	approveAt := ""
	steps, _ := s.Eng.ListSteps(ar.RequestID)
	for _, step := range steps {
		if step.StepType != approval.TypeApprove || step.Status != approval.StepApproved {
			continue
		}
		actorID = strings.TrimSpace(step.ActedBy)
		if actorID == "" {
			actorID = strings.TrimSpace(step.ApproverID)
		}
		if t := strings.TrimSpace(step.ActedAt); t != "" {
			approveAt = t
		}
		if step.ActMode == approval.ModeDelegate || step.ActMode == approval.ModeAdminEmergency {
			approveMark = "(대결)"
		}
	}
	if actorID == "" {
		actorID = req.UserID
	}
	png, name, tip = s.resolveStampIdentity(actorID)
	stamps["승인사인"] = png
	names["승인사인"] = name
	if tip != "" {
		names["승인사인#tip"] = tip
	}
	return stamps, names, approveMark, authorAt, approveAt
}

// FormatStampDate 결재란 표시용. Asia/Seoul 날짜만(시각 없음). 95-271
func FormatStampDate(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	loc, err := time.LoadLocation("Asia/Seoul")
	if err != nil {
		loc = time.FixedZone("KST", 9*3600)
	}
	layouts := []string{
		time.RFC3339Nano, time.RFC3339,
		"2006-01-02 15:04:05.000", "2006-01-02 15:04:05",
		"2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02",
	}
	for _, ly := range layouts {
		if t, e := time.ParseInLocation(ly, raw, loc); e == nil {
			return t.In(loc).Format("2006-01-02")
		}
		if t, e := time.Parse(ly, raw); e == nil {
			return t.In(loc).Format("2006-01-02")
		}
	}
	return raw
}

func (s *Service) userStamp(userID string) ([]byte, string) {
	userID = strings.TrimSpace(userID)
	if s == nil || s.DB == nil || userID == "" {
		return nil, userID
	}
	var full, user, path string
	err := s.DB.QueryRow(`SELECT COALESCE(full_name,''), COALESCE(username,''), COALESCE(signature_path,'') FROM users WHERE user_id=?`, userID).Scan(&full, &user, &path)
	if err != nil {
		return nil, model.PersonDisplayName("", "", userID)
	}
	raw := readStampPNG(path)
	mark := model.SignatureOrName(raw, full, user, userID)
	return mark.PNG, mark.Name
}

func readStampPNG(path string) []byte {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 {
		return nil
	}
	return b
}

// UserName 결재 단계 표시용 성명. 없으면 아이디, 그것도 없으면 사용자 ID. 95-272
func (s *Service) UserName(userID string) string {
	userID = strings.TrimSpace(userID)
	if s == nil || s.DB == nil || userID == "" {
		return userID
	}
	var full, user string
	if err := s.DB.QueryRow(`SELECT COALESCE(full_name,''), COALESCE(username,'') FROM users WHERE user_id=?`, userID).Scan(&full, &user); err != nil {
		return model.PersonDisplayName("", "", userID)
	}
	return model.PersonDisplayName(full, user, userID)
}

func withTip(c StampCell, tip string) StampCell {
	if tip != "" && !c.Empty {
		c.Tip = tip
	}
	return c
}

// resolveStampIdentity 결재란에 쓸 사인·이름. 95-273
//  1. 조직관리자 계정에 유효한 「실제 사용자」 연결이 있으면
//     계정 본인 사인 → 연결 사용자 사인 → 연결 사용자 이름 순으로 쓴다.
//  2. 연결이 없거나 무효(비활성·삭제·조직 불일치·관리 등급)면 종전대로 계정 사인, 없으면 계정 이름.
//
// 연결은 표시용 대체일 뿐이라 결재 이력(acted_by)은 건드리지 않는다. tip 은 화면 확인용 문구.
func (s *Service) resolveStampIdentity(userID string) (png []byte, name, tip string) {
	png, name = s.userStamp(userID)
	userID = strings.TrimSpace(userID)
	if s == nil || s.DB == nil || userID == "" {
		return png, name, ""
	}
	var role, org, linked string
	if err := s.DB.QueryRow(`SELECT COALESCE(role,''), COALESCE(org_id,''), COALESCE(linked_user_id,'') FROM users WHERE user_id=?`, userID).
		Scan(&role, &org, &linked); err != nil {
		return png, name, ""
	}
	linked = strings.TrimSpace(linked)
	if linked == "" || model.NormalizeRole(role) != model.RoleOrgAdmin || linked == userID {
		return png, name, ""
	}
	var lFull, lUser, lPath, lRole, lOrg, lDeleted string
	var lActive int
	if err := s.DB.QueryRow(`SELECT COALESCE(full_name,''), COALESCE(username,''), COALESCE(signature_path,''),
		COALESCE(role,''), COALESCE(org_id,''), COALESCE(deleted_at,''), is_active FROM users WHERE user_id=?`, linked).
		Scan(&lFull, &lUser, &lPath, &lRole, &lOrg, &lDeleted, &lActive); err != nil {
		return png, name, ""
	}
	if lActive != 1 || strings.TrimSpace(lDeleted) != "" || strings.TrimSpace(lOrg) == "" ||
		strings.TrimSpace(lOrg) != strings.TrimSpace(org) || model.IsAdminGrade(lRole) || model.NormalizeRole(lRole) == model.RoleCLevel {
		return png, name, ""
	}
	linkedName := model.PersonDisplayName(lFull, lUser, linked)
	if len(png) > 0 { // 계정 본인 사인이 우선. 이름은 확인용으로만 연결 사용자 이름.
		return png, linkedName, ""
	}
	tip = name + " 대신 연결 사용자 표시"
	if lp := readStampPNG(lPath); model.UsableSignaturePNG(lp) {
		return lp, linkedName, tip
	}
	return nil, linkedName, tip
}
