package handler

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// 95-284 §4.5: main.go 에 등록된 모든 라우트는 testdata/routes_95_284.txt 에 분류돼 있어야 한다.
// 분류: org(조직 건 데이터를 다룸 → 격리 매트릭스 대상) · admin(관리 화면) · global(조직과 무관).
// 새 라우트를 만들고 이 파일에 한 줄을 더하지 않으면 이 테스트가 실패한다.

var (
	reGroup = regexp.MustCompile(`^\s*(\w+)\s*:?=\s*(\w+)\.Group\("([^"]*)"`)
	reRoute = regexp.MustCompile(`^\s*(\w+)\.(GET|POST|PUT|DELETE|PATCH)\("([^"]*)"`)
)

// parseMainRoutes main.go 를 위에서 아래로 읽으며 「METHOD 전체경로」 목록을 만든다.
func parseMainRoutes(t *testing.T) []string {
	t.Helper()
	_, self, _, _ := runtime.Caller(0)
	dir := filepath.Dir(self)
	f, err := os.Open(filepath.Join(dir, "../../cmd/server/main.go"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	prefix := map[string]string{"e": "", "g": ""}
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if m := reGroup.FindStringSubmatch(line); m != nil {
			prefix[m[1]] = prefix[m[2]] + m[3]
			continue
		}
		if m := reRoute.FindStringSubmatch(line); m != nil {
			p, ok := prefix[m[1]]
			if !ok {
				continue
			}
			out = append(out, m[2]+" "+p+m[3])
		}
	}
	return out
}

func routeTestDir() string {
	_, self, _, _ := runtime.Caller(0)
	return filepath.Dir(self)
}

func loadRouteClasses(t *testing.T) map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(routeTestDir(), "testdata/routes_95_284.txt"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, ln := range strings.Split(string(b), "\n") {
		f := strings.Fields(ln)
		if len(f) != 3 || strings.HasPrefix(ln, "#") {
			continue
		}
		out[f[0]+" "+f[1]] = f[2]
	}
	return out
}

func TestEveryRouteIsClassified(t *testing.T) {
	routes := parseMainRoutes(t)
	if len(routes) < 500 {
		t.Fatalf("라우트를 %d개만 읽었다(파서가 깨졌는지 확인)", len(routes))
	}
	classes := loadRouteClasses(t)
	seen := map[string]bool{}
	var missing []string
	for _, r := range routes {
		seen[r] = true
		c, ok := classes[r]
		if !ok {
			missing = append(missing, r)
			continue
		}
		if c != "org" && c != "admin" && c != "global" {
			t.Errorf("%s: 알 수 없는 분류 %q", r, c)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("분류 없는 라우트 %d개 — testdata/routes_95_284.txt 에 org/admin/global 로 추가하세요:\n%s", len(missing), strings.Join(missing, "\n"))
	}
	var stale []string
	for k := range classes {
		if !seen[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("main.go 에 없는 분류 %d개 — 파일에서 지우세요:\n%s", len(stale), strings.Join(stale, "\n"))
	}
}
