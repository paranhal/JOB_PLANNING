package repository

import (
	"path/filepath"
	"testing"
)

// 95-233: 조직관리자 아이디에서 접두어를 한 번만 채운다(admin→'', md_admin→md, 규칙에 안 맞는 openarm은 미지정).
func TestOrgAdminLoginPrefixSeed(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,is_active) VALUES ('O02','O02','미디어','1'),('O07','O07','기획','1')`,
		`INSERT INTO users(user_id,username,password_hash,full_name,role,is_active,org_id,email) VALUES
		 ('U1','admin','x','a','org_admin',1,'O01','a@a'),('U2','md_admin','x','b','org_admin',1,'O02','b@a'),('U3','openarm','x','c','org_admin',1,'O07','c@a')`,
		`DELETE FROM app_settings WHERE setting_key='migration_org_admin_login_prefix_done'`,
		`UPDATE orgs SET admin_login_prefix=NULL`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	applyOrgAdminLoginPrefix(db)
	get := func(o string) interface{} {
		var v interface{}
		_ = db.QueryRow(`SELECT admin_login_prefix FROM orgs WHERE org_id=?`, o).Scan(&v)
		return v
	}
	if v := get("O01"); v != "" {
		t.Fatalf("O01 %#v", v)
	}
	if v := get("O02"); v != "md" {
		t.Fatalf("O02 %#v", v)
	}
	if v := get("O07"); v != nil {
		t.Fatalf("O07 %#v", v)
	}
}
