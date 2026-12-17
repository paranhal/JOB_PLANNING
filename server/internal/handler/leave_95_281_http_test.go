package handler

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// 95-281: 팀 휴가 표 머리글 정렬 + 예약(결재 중 + 승인 후 미도래) 통일.

// 소비에 묶인 예정 2일(8/20·21) + 소비에 묶이지 않은 승인 휴가 1일(8/24). 오늘은 2026-08-10.
func Test95_281_ScreensShareReservedValues(t *testing.T) {
	x, head, staff, led := setup280(t)
	if _, err := led.DB.Exec(`INSERT INTO leave_requests(leave_req_id,org_id,user_id,doc_no,type_key,period_mode,start_date,end_date,work_minutes,reason,status,deduct_minutes)
		VALUES ('LR-U','O01',?,'VI-LR-U','annual','days','2026-08-24','2026-08-24',480,'t','approved',0)`, staff.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := led.DB.Exec(`INSERT INTO leave_request_days(leave_req_id, leave_date, minutes) VALUES ('LR-U','2026-08-24',480)`); err != nil {
		t.Fatal(err)
	}
	// 부여 16 · 사용 12 → 잔여 4, 예약 3(예정 2 + 미연결 1), 사용 가능 1
	team := get277(t, x.e, head, "/leaves/team")
	adm := get277(t, x.e, head, "/admin/leaves")
	for name, body := range map[string]string{"팀 휴가": team, "연차 관리": adm} {
		if !strings.Contains(body, "data-reserved") || !strings.Contains(body, "결재 중 0일 · 승인 후 미도래 3일") {
			t.Fatalf("%s: 예약 툴팁 없음", name)
		}
		if strings.Contains(body, "· 예정") {
			t.Fatalf("%s: 잔여 칸의 「· 예정」 문구가 남아 있다", name)
		}
		if !strings.Contains(body, ">3일<") || !strings.Contains(body, "사용 가능 1일") {
			t.Fatalf("%s: 예약 3일·사용 가능 1일 값이 다르다", name)
		}
	}
	mine := get277(t, x.e, staff, "/leaves")
	if !strings.Contains(mine, "data-reserved") || !strings.Contains(mine, "사용 가능 1일") || strings.Contains(mine, "· 예정") {
		t.Fatal("내 연차 값 불일치")
	}
	form := get277(t, x.e, staff, "/leaves/new")
	if !strings.Contains(form, "예약 3일 · 사용 가능 <strong data-available>1일</strong>") || !strings.Contains(form, "신청 후 사용 가능") {
		t.Fatal("신청 폼 값 불일치")
	}
	// 수정 패널: 하한은 도래분, 예약 문구
	panel := get277(t, x.e, head, "/admin/leaves?user_id="+staff.UserID)
	for _, w := range []string{"예약(승인 후 미도래)", "data-correct-scheduled", "부여 − 사용, 예약 미차감", `data-scheduled="3"`} {
		if !strings.Contains(panel, w) {
			t.Fatalf("수정 패널 누락 %q", w)
		}
	}
}

func Test95_281_TeamTableHeadersAlignedAndColumnsMatch(t *testing.T) {
	x, head, _, _ := setup280(t)
	body := get277(t, x.e, head, "/leaves/team")
	i := strings.Index(body, "data-team-leave")
	i = strings.LastIndex(body[:i], "<table")
	tbl := body[i:]
	tbl = tbl[:strings.Index(tbl, "</table>")]
	ths := regexp.MustCompile(`<th\b[^>]*>`).FindAllString(tbl, -1)
	if len(ths) < 6 {
		t.Fatalf("th %d", len(ths))
	}
	for _, th := range ths {
		if !strings.Contains(th, "text-left") {
			t.Fatalf("th 에 text-left 없음: %s", th)
		}
	}
	cols := len(regexp.MustCompile(`<col\b`).FindAllString(tbl, -1))
	if cols != len(ths) {
		t.Fatalf("열 너비 %d ≠ 머리글 %d", cols, len(ths))
	}
	row := tbl[strings.Index(tbl, "<tbody"):]
	row = row[:strings.Index(row, "</tr>")]
	if n := len(regexp.MustCompile(`<td\b`).FindAllString(row, -1)); n != len(ths) {
		t.Fatalf("본문 열 %d ≠ 머리글 %d", n, len(ths))
	}
	if !strings.Contains(tbl, "w-full") {
		t.Fatal("표가 카드 폭을 채우지 않는다")
	}
}

// 같은 패턴(th 에 정렬 클래스가 없는 표)이 휴가 화면 템플릿 전체에 없어야 한다.
func Test95_281_AllLeaveTemplatesThAligned(t *testing.T) {
	_, self, _, _ := runtime.Caller(0)
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(self), "../../web/templates/leave/*.html"))
	if len(files) == 0 {
		t.Fatal("템플릿 없음")
	}
	re := regexp.MustCompile(`<th\b[^>]*>`)
	for _, f := range files {
		b, _ := os.ReadFile(f)
		// 전역 규칙(table thead th{text-align:center !important})을 이기려면 table.th-keep 이어야 한다.
		tables := regexp.MustCompile(`(?s)<table\b([^>]*)>(.*?)</table>`).FindAllStringSubmatch(string(b), -1)
		for _, m := range tables {
			if strings.Contains(m[2], "<thead") && !strings.Contains(m[1], "th-keep") {
				t.Errorf("%s: th-keep 없는 표 <table%s>", filepath.Base(f), m[1])
			}
		}
		for _, th := range re.FindAllString(string(b), -1) {
			if !strings.Contains(th, "text-left") && !strings.Contains(th, "text-right") && !strings.Contains(th, "text-center") {
				t.Errorf("%s: %s", filepath.Base(f), th)
			}
		}
	}
}

func Test95_281_Browser(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	x, head, staff, led := setup280(t)
	if _, err := led.DB.Exec(`UPDATE users SET profile_done=1, mobile='010-0000-0000', email='t281@example.test' WHERE user_id IN (?,?)`, head.UserID, staff.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := led.DB.Exec(`INSERT INTO leave_requests(leave_req_id,org_id,user_id,doc_no,type_key,period_mode,start_date,end_date,work_minutes,reason,status,deduct_minutes)
		VALUES ('LR-U','O01',?,'VI-LR-U','annual','days','2026-08-24','2026-08-24',480,'t','approved',0)`, staff.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := led.DB.Exec(`INSERT INTO leave_request_days(leave_req_id, leave_date, minutes) VALUES ('LR-U','2026-08-24',480)`); err != nil {
		t.Fatal(err)
	}
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	x.e.Static("/static", staticDir)
	srv := httptest.NewServer(x.e)
	t.Cleanup(srv.Close)
	cmd := exec.Command("node", "95_281_leave_team_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"HEAD_COOKIE="+jwtCookieUserClaims(t, head).Value, "STAFF_ID="+staff.UserID)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") || strings.Contains(s, "playwright") && strings.Contains(s, "install") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}
