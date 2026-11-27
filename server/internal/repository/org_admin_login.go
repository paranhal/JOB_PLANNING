package repository

import (
	"database/sql"
	"log"
)

// applyOrgAdminLoginPrefix 95-233: 근태허가원 결재자는 「조직 접두어+admin」 아이디로 만든 조직관리자만 인정한다.
// orgs.admin_login_prefix 가 NULL 이면 미지정(결재자 없음), 빈 문자열이면 아이디 「admin」 이다.
// 최초 1회, 이미 있는 조직관리자 아이디(예: md_admin → md, admin → 빈 값)에서 접두어를 채운다.
func applyOrgAdminLoginPrefix(db *sql.DB) {
	if db == nil {
		return
	}
	addNamedColumn(db, "orgs", "admin_login_prefix", `ALTER TABLE orgs ADD COLUMN admin_login_prefix TEXT`)
	const key = "migration_org_admin_login_prefix_done"
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key=?`, key).Scan(&done)
	if done != "" {
		return
	}
	rows, err := db.Query(`SELECT o.org_id, LOWER(u.username) FROM orgs o JOIN users u ON u.org_id=o.org_id
		WHERE o.admin_login_prefix IS NULL AND u.role='org_admin' AND COALESCE(u.is_active,1)=1
		  AND (LOWER(u.username)='admin' OR LOWER(u.username) LIKE '%\_admin' ESCAPE '\' OR LOWER(u.username) LIKE '%admin')
		ORDER BY o.org_id, u.username`)
	if err != nil {
		log.Printf("org admin login prefix: %v", err)
		return
	}
	type pair struct{ org, prefix string }
	var todo []pair
	seen := map[string]bool{}
	for rows.Next() {
		var org, un string
		if rows.Scan(&org, &un) != nil || seen[org] {
			continue
		}
		p := un[:len(un)-len("admin")]
		if len(p) > 0 && p[len(p)-1] == '_' {
			p = p[:len(p)-1]
		}
		seen[org] = true
		todo = append(todo, pair{org, p})
	}
	rows.Close()
	for _, t := range todo {
		_, _ = db.Exec(`UPDATE orgs SET admin_login_prefix=? WHERE org_id=? AND admin_login_prefix IS NULL`, t.prefix, t.org)
	}
	_, _ = db.Exec(`INSERT OR REPLACE INTO app_settings(setting_key, setting_value, updated_at) VALUES(?,?,datetime('now'))`, key, "done")
	log.Printf("org admin login prefix: 조직 %d곳 채움", len(todo))
}
