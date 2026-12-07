package handler

import (
	"customer-support/internal/appclock"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-262 #11 브라우저: 조치의 13:00·60분이 일정표 일 화면에 13:00~14:00 으로 보인다.
func TestASActionTimeBrowser95_262(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	e, db, me, _, repo := seedPersonalBoard(t, "sqlite", filepath.Join(t.TempDir(), "ast262.db"))
	if _, err := db.Exec(`INSERT INTO customers (customer_id, org_name, official_name, is_active) VALUES ('C1','가나도서관','가나도서관',1)`); err != nil {
		t.Fatal(err)
	}
	day := appclock.Now().Format(dateLayout)
	asRepo := repository.NewASRepo(db)
	as := &model.ASReceipt{CustomerID: "C1", ReceiptChannel: "phone", Requester: "홍", Symptom: "게이트 오작동", Urgency: "normal",
		Priority: "normal", AssignedTo: me.FullName, ReceiptDatetime: appclock.Now(), Status: "assigned", VisitScheduledDate: day, OrgID: model.OrgIDLibrary}
	if err := asRepo.Create(as); err != nil {
		t.Fatal(err)
	}
	if err := repo.SyncASDailyTaskFromReceipt(as); err != nil {
		t.Fatal(err)
	}
	if err := repository.NewASActionSetRepo(db).Upsert(&model.ASActionSet{ASID: as.ASID, Seq: 1, State: "final", WorkDate: day, StartTime: "13:00", DurationMin: 60}); err != nil {
		t.Fatal(err)
	}
	if err := repo.SyncASDailyTaskFromReceipt(as); err != nil {
		t.Fatal(err)
	}
	ck := jwtCookieVerified(t, me)
	staticDir, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-262"))
	cmd := exec.Command("node", "95_262_as_time_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL, "AUTH_COOKIE="+ck.Value, "SCREENSHOT_DIR="+shot, "DAY="+day)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		if s := string(out); strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v", err)
	}
}
