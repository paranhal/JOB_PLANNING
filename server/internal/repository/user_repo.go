package repository

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"customer-support/internal/audit"
	"customer-support/internal/model"
)

type UserRepo struct{ db *sql.DB }

func NewUserRepo(db *sql.DB) *UserRepo { return &UserRepo{db: db} }

func foldLegacyRole(u *model.User) {
	if u == nil {
		return
	}
	u.Role = model.NormalizeRole(u.Role)
	if u.Role == model.RoleObserver {
		u.Role = model.RoleOrgAdmin
		u.IsReadOnly = true
	}
	if u.Role == model.RoleTester {
		u.IsTest = true
		b := model.NormalizeRole(u.BaseRole)
		if b == model.RoleSales || b == model.RoleTech || b == model.RoleSupport {
			u.Role = b
		} else {
			u.Role = model.RoleSupport
		}
	}
	u.BaseRole = ""
}

const userSelect = `SELECT user_id, username, full_name, role,
	COALESCE(permissions,''), is_active, COALESCE(org_id,''), COALESCE(base_role,''),
	COALESCE(mobile,''), COALESCE(tel,''), COALESCE(email,''), COALESCE(signature_path,''),
	COALESCE(signature_path2,''),
	COALESCE(signature_box,''),
	COALESCE(profile_done,0), COALESCE(username_changed_at,''), COALESCE(is_test,0),
	COALESCE(is_readonly,0), created_at,
	COALESCE(deleted_at,''), COALESCE(deleted_by,''), COALESCE(delete_reason,''), COALESCE(must_change_password,0), COALESCE(linked_user_id,'') FROM users`
const userSelectAuth = `SELECT user_id, username, password_hash, full_name, role,
	COALESCE(permissions,''), is_active, COALESCE(org_id,''), COALESCE(base_role,''),
	COALESCE(mobile,''), COALESCE(tel,''), COALESCE(email,''), COALESCE(signature_path,''),
	COALESCE(signature_path2,''),
	COALESCE(signature_box,''),
	COALESCE(profile_done,0), COALESCE(username_changed_at,''), COALESCE(is_test,0),
	COALESCE(is_readonly,0), created_at,
	COALESCE(deleted_at,''), COALESCE(deleted_by,''), COALESCE(delete_reason,''), COALESCE(must_change_password,0), COALESCE(linked_user_id,'') FROM users`

func scanUser(rows interface {
	Scan(dest ...interface{}) error
}, withPassword bool) (model.User, error) {
	var u model.User
	var active, profileDone, isTest, isRO, mustCh int
	var createdStr string
	var err error
	if withPassword {
		err = rows.Scan(&u.UserID, &u.Username, &u.PasswordHash, &u.FullName, &u.Role,
			&u.Permissions, &active, &u.OrgID, &u.BaseRole,
			&u.Mobile, &u.Tel, &u.Email, &u.SignaturePath, &u.SignaturePath2, &u.SignatureBox, &profileDone, &u.UsernameChangedAt, &isTest, &isRO, &createdStr,
			&u.DeletedAt, &u.DeletedBy, &u.DeleteReason, &mustCh, &u.LinkedUserID)
	} else {
		err = rows.Scan(&u.UserID, &u.Username, &u.FullName, &u.Role,
			&u.Permissions, &active, &u.OrgID, &u.BaseRole,
			&u.Mobile, &u.Tel, &u.Email, &u.SignaturePath, &u.SignaturePath2, &u.SignatureBox, &profileDone, &u.UsernameChangedAt, &isTest, &isRO, &createdStr,
			&u.DeletedAt, &u.DeletedBy, &u.DeleteReason, &mustCh, &u.LinkedUserID)
	}
	if err != nil {
		return u, err
	}
	u.Role = model.NormalizeRole(u.Role)
	u.IsActive = active == 1
	u.ProfileDone = profileDone == 1
	u.IsTest = isTest == 1
	u.IsReadOnly = isRO == 1
	u.MustChangePassword = mustCh == 1
	u.CreatedAt = parseTime(createdStr)
	u.BaseRole = ""
	return u, nil
}

func (r *UserRepo) ListAll() ([]model.User, error) {
	rows, err := r.db.Query(userSelect + ` WHERE TRIM(COALESCE(deleted_at,''))='' ORDER BY full_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []model.User
	for rows.Next() {
		u, err := scanUser(rows, false)
		if err != nil {
			return nil, err
		}
		items = append(items, u)
	}
	return items, rows.Err()
}

func (r *UserRepo) ListTechActive() ([]model.User, error) {
	rows, err := r.db.Query(userSelect + `
		WHERE is_active=1 AND TRIM(COALESCE(deleted_at,''))='' AND role IN ('tech','admin')
		ORDER BY full_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []model.User
	for rows.Next() {
		u, err := scanUser(rows, false)
		if err != nil {
			return nil, err
		}
		items = append(items, u)
	}
	return items, rows.Err()
}

// LookupAccountingAssignees 전 조직 활성 내부 직원. 95-88 회계 담당 후보. org_id 무필터(허용 목록).
func (r *UserRepo) LookupAccountingAssignees() ([]model.User, error) {
	if r == nil || r.db == nil {
		return nil, nil
	}
	q := userSelect + `
		WHERE is_active=1 AND TRIM(COALESCE(deleted_at,''))=''
		  AND LOWER(TRIM(COALESCE(username,''))) NOT IN ('vsadmin')
		  AND LOWER(TRIM(COALESCE(role,''))) NOT IN ('partner')
		  AND TRIM(COALESCE(full_name,''))<>''
		  AND full_name NOT LIKE 'USR-%'
		ORDER BY COALESCE(org_id,''), full_name`
	rows, err := r.db.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []model.User
	for rows.Next() {
		u, err := scanUser(rows, false)
		if err != nil {
			return nil, err
		}
		if !model.IsInternalStaffRole(u.Role) {
			continue
		}
		items = append(items, u)
	}
	return items, rows.Err()
}

func (r *UserRepo) ListAssignableInOrgs(orgIDs []string) ([]model.User, error) {
	seen := map[string]struct{}{}
	var out []model.User
	for _, raw := range orgIDs {
		org := strings.TrimSpace(raw)
		if org == "" || org == OrgAll {
			continue
		}
		list, err := r.ListAssignable(org)
		if err != nil {
			return nil, err
		}
		for _, u := range list {
			if _, ok := seen[u.UserID]; ok {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(u.Username), "vsadmin") {
				continue
			}
			if model.NormalizeRole(u.Role) == model.RolePartner {
				continue
			}
			seen[u.UserID] = struct{}{}
			out = append(out, u)
		}
	}
	return out, nil
}

func (r *UserRepo) ListAssignable(orgID string) ([]model.User, error) {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" {
		return nil, fmt.Errorf("orgID required")
	}
	q := userSelect + `
		WHERE is_active=1 AND TRIM(COALESCE(deleted_at,''))='' AND role IN ('admin','org_admin','tech','office','support','receipt','sales')`
	var args []any
	if orgID != OrgAll {
		q += assigneeOrgCond(orgID)
		args = append(args, orgID)
	}
	q += ` ORDER BY full_name`
	rows, err := r.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []model.User
	for rows.Next() {
		u, err := scanUser(rows, false)
		if err != nil {
			return nil, err
		}
		items = append(items, u)
	}
	return items, rows.Err()
}

// AssigneeNamesOnWork 조직 업무에 등장하는 담당자 이름(사용자 목록에 없는 이름 포함). 93-1·94-3
func (r *UserRepo) AssigneeNamesOnWork(orgID string) []string {
	if r == nil || r.db == nil {
		return nil
	}
	orgID = strings.TrimSpace(orgID)
	orgCondAS := ""
	orgCondTask := ""
	var argsAS, argsTask []any
	if orgID != "" && orgID != OrgAll {
		orgCondAS = assigneeOrgCond(orgID)
		orgCondTask = orgCondAS
		argsAS = append(argsAS, orgID)
		argsTask = append(argsTask, orgID)
	}
	q := `
SELECT DISTINCT name FROM (
  SELECT TRIM(assigned_to) AS name FROM as_receipts WHERE TRIM(COALESCE(assigned_to,''))<>''` + orgCondAS + `
  UNION
  SELECT TRIM(assignee) FROM work_tasks WHERE TRIM(COALESCE(assignee,''))<>''` + orgCondTask + `
) WHERE name<>'' ORDER BY name`
	args := append(argsAS, argsTask...)
	rows, err := r.db.Query(q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	chk := NewAssigneeOrgChecker(r.db)
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return out
		}
		// 95-215 후속: 다른 조직 직원의 이름은 「사용자 미등록」 후보로도 올리지 않는다(어느 직원과도 안 맞는 이름만 남는다).
		if orgID != "" && orgID != OrgAll && chk.KnownUser(n) && !chk.Belongs(orgID, n) {
			continue
		}
		out = append(out, n)
	}
	return out
}

func (r *UserRepo) GetByUsername(username string) (*model.User, error) {
	row := r.db.QueryRow(userSelectAuth+` WHERE username = ? COLLATE NOCASE`, username)
	u, err := scanUser(row, true)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if u.IsDeleted() {
		return nil, nil
	}
	return &u, nil
}

// FindAssignable 사용자 ID·로그인명·표시명으로 배정 대상 사용자를 찾는다. 조직 인자 필수. §42.5 · D-104
func (r *UserRepo) FindAssignable(orgID, idOrName string) *model.User {
	idOrName = strings.TrimSpace(idOrName)
	if r == nil || idOrName == "" {
		return nil
	}
	users, err := r.ListAssignable(orgID)
	if err != nil {
		return nil
	}
	for i := range users {
		u := users[i]
		if u.UserID == idOrName || u.Username == idOrName || strings.TrimSpace(u.FullName) == idOrName {
			return &u
		}
	}
	return nil
}

func (r *UserRepo) GetByID(id string) (*model.User, error) {
	row := r.db.QueryRow(userSelectAuth+` WHERE user_id=?`, id)
	u, err := scanUser(row, true)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *UserRepo) Create(u *model.User) error {
	u.UserID = newID("USR")
	foldLegacyRole(u)
	if strings.TrimSpace(u.OrgID) == "" && testInsertOrg != "" && u.Role != model.RoleVisionAdmin && u.Role != model.RoleCLevel {
		u.OrgID = testInsertOrg // 95-284 §4.3: 테스트 픽스처 전용(운영은 testInsertOrg 가 비어 있다)
	}
	if model.IsAdminGrade(u.Role) {
		u.IsTest = false
	}
	u.MarkProfileDoneIfComplete()
	_, err := r.db.Exec(`
		INSERT INTO users (user_id,username,password_hash,full_name,role,permissions,is_active,org_id,base_role,
			mobile,tel,email,signature_path,profile_done,is_test,is_readonly,created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		u.UserID, u.Username, u.PasswordHash, u.FullName, u.Role, u.Permissions,
		boolToInt(u.IsActive), u.OrgID, u.BaseRole,
		u.Mobile, u.Tel, u.Email, u.SignaturePath, boolToInt(u.ProfileDone), boolToInt(u.IsTest),
		boolToInt(u.IsReadOnly),
		time.Now().Format("2006-01-02 15:04:05"))
	if err != nil {
		return err
	}
	logCreate(r.db, "users", "user_id", u.UserID, u.FullName)
	rememberUserName(u.UserID, u.FullName)
	_ = NewAccountRepo(r.db).Reserve(u.Username, u.UserID, model.ReserveCurrent)
	_ = NewAccountRepo(r.db).AddLifecycle(u.UserID, model.LifeCreated, u.UserID, "계정 생성", "")
	if u.MustChangePassword {
		_ = r.SetMustChangePassword(u.UserID, true)
	}
	return nil
}

func (r *UserRepo) Update(u *model.User) error {
	foldLegacyRole(u)
	if model.IsAdminGrade(u.Role) {
		u.IsTest = false
	}
	u.MarkProfileDoneIfComplete()
	err := touchUpdate(r.db, "users", "user_id", u.UserID, u.FullName, func() error {
		_, err := r.db.Exec(`
		UPDATE users SET full_name=?,role=?,permissions=?,is_active=?,base_role=?,org_id=?,
			mobile=?,tel=?,email=?,profile_done=?,is_test=?,is_readonly=?,linked_user_id=? WHERE user_id=?`,
			u.FullName, u.Role, u.Permissions, boolToInt(u.IsActive), u.BaseRole, u.OrgID,
			u.Mobile, u.Tel, u.Email, boolToInt(u.ProfileDone), boolToInt(u.IsTest), boolToInt(u.IsReadOnly), u.LinkedUserID, u.UserID)
		return err
	})
	if err == nil {
		rememberUserName(u.UserID, u.FullName)
		_ = releaseIneligibleOrgHead(r.db, u.UserID, "system")
		if !u.IsActive {
			NewAssignmentRepo(r.db).ReturnForUser(u.UserID) // 95-225: 비활성화되면 대기·보류 배정을 배정자에게 반환
		}
	}
	return err
}

// UpdateAudited 사용자 한 줄과 감사 한 줄을 같은 트랜잭션으로 남긴다. 감사 실패 시 변경을 되돌린다.
func (r *UserRepo) UpdateAudited(u *model.User, reason, summary, beforeJSON, afterJSON string) error {
	if r == nil || r.db == nil || u == nil {
		return fmt.Errorf("계정이 없습니다")
	}
	foldLegacyRole(u)
	if model.IsAdminGrade(u.Role) {
		u.IsTest = false
	}
	u.MarkProfileDoneIfComplete()
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	_, err = tx.Exec(`
		UPDATE users SET full_name=?,role=?,permissions=?,is_active=?,base_role=?,org_id=?,
			mobile=?,tel=?,email=?,profile_done=?,is_test=?,is_readonly=?,linked_user_id=? WHERE user_id=?`,
		u.FullName, u.Role, u.Permissions, boolToInt(u.IsActive), u.BaseRole, u.OrgID,
		u.Mobile, u.Tel, u.Email, boolToInt(u.ProfileDone), boolToInt(u.IsTest), boolToInt(u.IsReadOnly), u.LinkedUserID, u.UserID)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := audit.InsertTx(tx, audit.ActionUpdate, "users", "user_id", u.UserID, u.FullName,
		beforeJSON, afterJSON, reason, summary); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := releaseIneligibleOrgHead(tx, u.UserID, "system"); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	rememberUserName(u.UserID, u.FullName)
	if !u.IsActive {
		NewAssignmentRepo(r.db).ReturnForUser(u.UserID) // 95-225
	}
	return nil
}

func (r *UserRepo) UpdateSignatureBox(userID, box string) error {
	userID = strings.TrimSpace(userID)
	if r == nil || r.db == nil || userID == "" {
		return fmt.Errorf("계정이 없습니다")
	}
	return touchUpdate(r.db, "users", "user_id", userID, "사인칸", func() error {
		_, err := r.db.Exec(`UPDATE users SET signature_box=? WHERE user_id=?`, strings.TrimSpace(box), userID)
		return err
	})
}

func (r *UserRepo) UpdateSignaturePath(userID, path string) error {
	userID = strings.TrimSpace(userID)
	if r == nil || r.db == nil || userID == "" {
		return fmt.Errorf("계정이 없습니다")
	}
	return touchUpdate(r.db, "users", "user_id", userID, "사인", func() error {
		_, err := r.db.Exec(`UPDATE users SET signature_path=? WHERE user_id=?`, strings.TrimSpace(path), userID)
		return err
	})
}

func (r *UserRepo) UpdateSignaturePath2(userID, path string) error {
	userID = strings.TrimSpace(userID)
	if r == nil || r.db == nil || userID == "" {
		return fmt.Errorf("계정이 없습니다")
	}
	return touchUpdate(r.db, "users", "user_id", userID, "사인2", func() error {
		_, err := r.db.Exec(`UPDATE users SET signature_path2=? WHERE user_id=?`, strings.TrimSpace(path), userID)
		return err
	})
}

func (r *UserRepo) CountRole(role string) int {
	if r == nil || r.db == nil {
		return 0
	}
	var n int
	_ = r.db.QueryRow(`SELECT COUNT(*) FROM users WHERE role=? AND is_active=1 AND TRIM(COALESCE(deleted_at,''))=''`, model.NormalizeRole(role)).Scan(&n)
	return n
}

func (r *UserRepo) DeleteUserAccount(userID string) error {
	return r.SoftDelete(userID, "", "")
}

// SyncProfileOrg 95-242: 조직원 추가·삭제 때 employee_profiles.org_id 를 users.org_id 와 맞춘다(프로필 행이 있을 때만).
func (r *UserRepo) SyncProfileOrg(userID, orgID string) {
	if r == nil || r.db == nil || strings.TrimSpace(userID) == "" {
		return
	}
	_, _ = r.db.Exec(`UPDATE employee_profiles SET org_id=?, is_org_head=0 WHERE user_id=?`, orgID, userID)
}

// AddOrgMember 소속 인원 추가. 68에서 교체: 직접 생성 → 등록 요청.
func (r *UserRepo) AddOrgMember(u *model.User) error {
	return r.Create(u)
}

func (r *UserRepo) UpdatePassword(id, hash string) error {
	return touchUpdate(r.db, "users", "user_id", id, "비밀번호", func() error {
		_, err := r.db.Exec(`UPDATE users SET password_hash=?, must_change_password=0 WHERE user_id=?`, hash, id)
		return err
	})
}

// ReplacePasswordHash 해시만 바꾼다. must_change_password는 건드리지 않는다.
func (r *UserRepo) ReplacePasswordHash(id, hash string) error {
	return touchUpdate(r.db, "users", "user_id", id, "비밀번호", func() error {
		_, err := r.db.Exec(`UPDATE users SET password_hash=? WHERE user_id=?`, hash, id)
		return err
	})
}

// PasswordHashStats 사용자 비밀번호 해시 전환 현황 (건수만, 해시 값은 반환하지 않음).
func (r *UserRepo) PasswordHashStats() (total, bcryptN int, err error) {
	err = r.db.QueryRow(`
		SELECT COUNT(*),
		       COALESCE(SUM(CASE
		         WHEN password_hash LIKE '$2a$%'
		           OR password_hash LIKE '$2b$%'
		           OR password_hash LIKE '$2y$%' THEN 1 ELSE 0 END), 0)
		FROM users`).Scan(&total, &bcryptN)
	return
}

// EnsureAdmin 최초 관리자 계정이 없으면 생성
func (r *UserRepo) EnsureAdmin(hash string) error {
	var count int
	r.db.QueryRow(`SELECT COUNT(*) FROM users WHERE role IN ('admin','org_admin','vision_admin') OR username='admin'`).Scan(&count)
	if count > 0 {
		return nil
	}
	admin := &model.User{
		Username:     "admin",
		PasswordHash: hash,
		FullName:     "관리자",
		Role:         model.RoleOrgAdmin,
		Permissions:  "",
		IsActive:     true,
		OrgID:        model.OrgIDLibrary,
		Email:        "admin@local",
		ProfileDone:  true,
	}
	return r.Create(admin)
}

// EnsureObserver 읽기전용 조직관리자 obs (없으면 생성)
func (r *UserRepo) EnsureObserver(hash string) error {
	var n int
	_ = r.db.QueryRow(`SELECT COUNT(*) FROM users WHERE username='obs'`).Scan(&n)
	if n > 0 {
		_, _ = r.db.Exec(`
			UPDATE users SET role=?, is_readonly=1, base_role='', permissions=''
			WHERE username='obs' AND role IN ('observer','viewer')`,
			model.RoleOrgAdmin)
		return nil
	}
	u := &model.User{
		Username:     "obs",
		PasswordHash: hash,
		FullName:     "옵저버",
		Role:         model.RoleOrgAdmin,
		IsReadOnly:   true,
		IsActive:     true,
		OrgID:        model.OrgIDLibrary,
		Mobile:       "010-0000-0000",
		ProfileDone:  true,
	}
	return r.Create(u)
}

type headSQL interface {
	Exec(query string, args ...any) (sql.Result, error)
	QueryRow(query string, args ...any) *sql.Row
}

// releaseIneligibleOrgHead 팀장이 비활성·삭제·읽기 전용·조직 이동·역할 변경으로 후보에서 빠지면 지정을 해제하고 이력을 남긴다.
func releaseIneligibleOrgHead(q headSQL, userID, actedBy string) error {
	if q == nil || strings.TrimSpace(userID) == "" {
		return nil
	}
	var orgID string
	var head int
	err := q.QueryRow(`SELECT org_id, is_org_head FROM employee_profiles WHERE user_id=?`, userID).Scan(&orgID, &head)
	if err == sql.ErrNoRows || head != 1 {
		return nil
	}
	if err != nil {
		return err
	}
	var eligible int
	if err := q.QueryRow(`SELECT COUNT(*) FROM users
		WHERE user_id=? AND org_id=? AND role IN ('org_admin','admin')
		  AND COALESCE(is_readonly,0)=0 AND COALESCE(is_active,1)=1
		  AND TRIM(COALESCE(deleted_at,''))=''`, userID, orgID).Scan(&eligible); err != nil {
		return err
	}
	if eligible == 1 {
		return nil
	}
	if _, err := q.Exec(`UPDATE employee_profiles SET is_org_head=0, updated_at=CURRENT_TIMESTAMP WHERE user_id=? AND is_org_head=1`, userID); err != nil {
		return err
	}
	if strings.TrimSpace(actedBy) == "" {
		actedBy = "system"
	}
	_, err = q.Exec(`INSERT INTO org_head_history(history_id, org_id, prev_user_id, new_user_id, acted_by, acted_at, pending_mode, pending_moved)
		VALUES (?,?,?,?,?,?,'auto',0)`, newID("OHH"), orgID, userID, "", actedBy, model.LocalNowString())
	return err
}
