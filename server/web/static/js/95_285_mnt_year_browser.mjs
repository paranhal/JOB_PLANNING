import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const base = process.env.BASE_URL;
const cookie = process.env.AUTH_COOKIE;
const plan = process.env.PLAN_ID;
const visit = process.env.VISIT_ID;

async function launch() {
  const { chromium } = require("playwright");
  let last = null;
  for (const extra of [{ channel: "chrome" }, {}]) {
    try {
      return await chromium.launch(Object.assign({ headless: true }, extra));
    } catch (e) {
      last = e;
    }
  }
  throw last;
}

function check(ok, msg) {
  if (!ok) throw new Error(msg);
}

const browser = await launch();
try {
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await ctx.addCookies([{ name: "token", value: cookie, url: base }]);
  const page = await ctx.newPage();
  const dialogs = [];
  let accept = true;
  page.on("dialog", async (d) => {
    dialogs.push(d.message());
    if (accept) await d.accept();
    else await d.dismiss();
  });
  const dec = `${base}/maintenance/${plan}?view=calendar&month=12&all=1`;
  await page.goto(dec, { waitUntil: "load" });
  check(await page.getByText("2027년 계획 만들기").count() > 0, "계획 없음 › 링크");

  const drop = () => page.evaluate(async (id) => window.MntCalendarDnd.commitDrop(id, "2027-01-04", "2026-12-15"), visit);

  // 계획이 없으면 생성 확인만 묻고, 취소하면 저장하지 않는다
  accept = false;
  await drop();
  check(dialogs.length === 1 && dialogs[0].includes("만들고 옮길까요"), "생성 확인(취소): " + dialogs);

  // 확인 → 계획 없음 → 생성 확인 → 저장 후 새로 읽기
  accept = true;
  dialogs.length = 0;
  await Promise.all([page.waitForEvent("load"), drop().catch(() => {})]);
  check(dialogs.length === 1 && dialogs[0].includes("만들고 옮길까요"), "생성 확인: " + dialogs);
  await page.getByText("2027년 계획으로 옮겼습니다").first().waitFor();
  const other = page.locator(".mnt-cal-chip-other");
  check(await other.count() === 1, "읽기 전용 칩");

  // 12월 → › → 2027년 1월
  await page.locator('#mnt-cal-main a[aria-label="다음 달"]').click();
  await page.waitForLoadState("load");
  check(page.url().includes("month=1") && !page.url().includes(plan), "2027 계획 1월: " + page.url());
  check(await page.locator(`#mnt-cal-grid [data-visit-id="${visit}"]`).count() === 1, "옮긴 방문");

  // 12월 화면의 1월 칸을 누르면 2027 계획의 그 날짜로 간다
  await page.goto(dec, { waitUntil: "load" });
  await page.locator('.mnt-cal-cell[data-date="2027-01-06"]').click();
  await page.waitForURL(/month=1&/);
  check(!page.url().includes(plan), "1월 칸 클릭 이동: " + page.url());

  // 12월 화면에서 방문 추가 2027-01-05
  await page.goto(dec, { waitUntil: "load" });
  await page.getByRole("button", { name: "＋ 방문 추가" }).first().click();
  const form = page.locator("form[data-mnt-visit-form]").first();
  await form.locator('[name="visit_date"]').fill("2027-01-05");
  await page.waitForTimeout(100);
  check((await form.locator("[data-mnt-year-note]").innerText()).includes("2027년 계획에 등록됩니다"), "안내 문구");
  await form.locator('[name="visit_date"]').fill("2028-01-05");
  await page.waitForTimeout(100);
  check((await form.locator("[data-mnt-year-note]").innerText()).includes("만들지 묻습니다"), "계획 없음 안내");
  // 계획 없는 해로 저장하면 먼저 묻고, 취소하면 보내지 않는다
  accept = false;
  dialogs.length = 0;
  await form.evaluate((f) => {
    f.noValidate = true;
    f.requestSubmit();
  });
  await page.waitForTimeout(200);
  check(dialogs.length === 1 && dialogs[0].includes("2028년 계획을 만들고 저장할까요"), "방문 추가 생성 확인: " + dialogs);
  accept = true;
  await form.locator('[name="visit_date"]').fill("2027-01-05");
  await form.evaluate((f) => {
    f.querySelectorAll('[name="assignee_multi"],[name="assignee_user_id"],[name="assignee_user_ids"],[name="owner_user_id"],[name="assignee"]').forEach((n) => n.remove());
    for (const [name, value] of [["customer_id", "c107a"], ["assignee", "최혜영"]]) {
      let el = f.querySelector(`input[name="${name}"]`);
      if (!el) {
        el = document.createElement("input");
        el.type = "hidden";
        el.name = name;
        f.appendChild(el);
      }
      el.value = value;
    }
    f.noValidate = true;
    f.submit();
  });
  await page.waitForLoadState("load");
  await page.waitForTimeout(500);
  console.log("after add", page.url());
} finally {
  await browser.close();
}
