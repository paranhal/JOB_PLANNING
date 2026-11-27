package approval

import (
	"database/sql"
	"strings"
)

// scanLeaveApprover 근태허가원 최종 결재자(95-233).
// 「조직 접두어+admin」(또는 접두어+_admin) 아이디로 로그인하는 쓰기 가능한 조직관리자만 인정한다.
// 접두어는 orgs.admin_login_prefix(NULL=미지정, 빈 값=아이디 admin). 팀장 지정이 있어도 이 아이디 규칙에 맞아야 한다.
func scanLeaveApprover(q rowQuery, orgID string) (string, error) {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" {
		return "", nil
	}
	var userID string
	err := q.QueryRow(`SELECT u.user_id FROM users u
		JOIN orgs o ON o.org_id=u.org_id
		LEFT JOIN employee_profiles ep ON ep.user_id=u.user_id
		WHERE u.org_id=? AND o.admin_login_prefix IS NOT NULL
		  AND u.role IN ('org_admin','admin')
		  AND COALESCE(u.is_readonly,0)=0 AND COALESCE(u.is_active,1)=1
		  AND LOWER(TRIM(u.username)) IN (LOWER(o.admin_login_prefix)||'admin', LOWER(o.admin_login_prefix)||'_admin')
		ORDER BY COALESCE(ep.is_org_head,0) DESC, u.user_id LIMIT 1`, orgID).Scan(&userID)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", nil
		}
		return "", err
	}
	return userID, nil
}

func (e *Engine) LeaveApprover(orgID string) (string, error) { return scanLeaveApprover(e.DB, orgID) }

func (e *Engine) LeaveApproverTx(tx *sql.Tx, orgID string) (string, error) {
	if tx == nil {
		return e.LeaveApprover(orgID)
	}
	return scanLeaveApprover(tx, orgID)
}
