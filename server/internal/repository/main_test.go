package repository

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	SetTestInsertOrg("O01") // 95-284 §4.3: 운영은 빈 소속 저장을 거부한다. 기존 테스트 픽스처만 O01 로 채운다.
	os.Exit(m.Run())
}

// withoutTestInsertOrg 빈 소속 거부(운영 동작)를 검사하는 테스트에서 테스트용 기본 소속을 잠시 끈다.
func withoutTestInsertOrg(t *testing.T) {
	t.Helper()
	prev := testInsertOrg
	SetTestInsertOrg("")
	t.Cleanup(func() { SetTestInsertOrg(prev) })
}
