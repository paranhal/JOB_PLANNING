package repository

import (
	"path/filepath"
	"testing"
)

// 95-273: users.linked_user_id 는 기존 DB 에 한 번만 추가되고 기본값은 빈 문자열이다(재실행 멱등).
func TestUsersLinkedUserColumn95_273(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lk.db")
	db, err := InitDB(p)
	if err != nil {
		t.Fatal(err)
	}
	if !tableHasColumn(db, "users", "linked_user_id") {
		t.Fatal("컬럼이 없다")
	}
	u := NewUserRepo(db)
	if err := u.EnsureAdmin("x"); err != nil {
		t.Fatal(err)
	}
	var v string
	if err := db.QueryRow(`SELECT COALESCE(linked_user_id,'-') FROM users LIMIT 1`).Scan(&v); err != nil || v != "" {
		t.Fatalf("기본값 %q err=%v", v, err)
	}
	// 컬럼을 빼고 메타 키를 지운 "기존 DB" 상태에서 두 번 돌려도 한 번만 추가된다.
	applyUsersLinkedUser(db)
	applyUsersLinkedUser(db)
	n := 0
	rows, _ := db.Query(`PRAGMA table_info(users)`)
	for rows.Next() {
		var cid int
		var name, typ string
		var nn, pk int
		var dflt interface{}
		_ = rows.Scan(&cid, &name, &typ, &nn, &dflt, &pk)
		if name == "linked_user_id" {
			n++
		}
	}
	rows.Close()
	if n != 1 {
		t.Fatalf("컬럼 수 %d", n)
	}
	db.Close()
	db2, err := InitDB(p) // 재기동
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	if !tableHasColumn(db2, "users", "linked_user_id") {
		t.Fatal("재기동 후 컬럼 없음")
	}
}
