package handler

import (
	"customer-support/internal/repository"
	"html/template"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// 모듈 테스트 시 html/template 이 web/templates 를 찾을 수 있도록 작업 디렉터리를 server 루트로 맞춘다.
func TestMain(m *testing.M) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..")
	if err := os.Chdir(root); err != nil {
		panic(err)
	}
	repository.SetTestInsertOrg("O01") // 95-284 §4.3: 운영은 빈 소속 저장을 거부한다. 기존 테스트 픽스처만 O01 로 채운다.
	testSharedRenderer = &TemplateRenderer{cache: map[string]*template.Template{}}
	os.Exit(m.Run())
}

// fixtureOrg 95-284 §4.3: 운영에서는 소속 빈 사용자의 조직이 O01 로 바뀌지 않는다. 기존 테스트 픽스처만 O01 로 본다.
func fixtureOrg(org string) string {
	if org == "" {
		return "O01"
	}
	return org
}
