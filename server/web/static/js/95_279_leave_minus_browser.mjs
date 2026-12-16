import { createRequire } from "node:module";
const require = createRequire(import.meta.url);
const base = process.env.BASE_URL, cookie = process.env.HEAD_COOKIE, uid = process.env.STAFF_ID;
if (!base || !cookie || !uid) { console.error("env"); process.exit(1); }
async function launch() {
  const { chromium } = require("playwright");
  let last = null;
  for (const extra of [{ channel: "chrome" }, {}]) {
    try { return await chromium.launch(Object.assign({ headless: true }, extra)); } catch (e) { last = e; }
  }
  throw last;
}
function fail(m, x) { console.error(m, x || ""); process.exit(1); }
const browser = await launch();
try {
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  const u = new URL(base);
  await context.addCookies([{ name: "token", value: cookie, url: base }, { name: "token", value: cookie, domain: u.hostname, path: "/" }]);
  const page = await context.newPage();
  page.on("response", (r) => { if (process.env.DEBUG_NAV && r.request().isNavigationRequest()) console.log(r.status(), r.url()); });
  await page.goto(base + "/admin/leaves?user_id=" + uid, { waitUntil: "domcontentloaded" });
  await page.waitForSelector('[data-correct-open][data-user="' + uid + '"]');
  await page.locator('[data-correct-open][data-user="' + uid + '"]').click();
  const panel = page.locator("#correct-panel");
  await panel.waitFor({ state: "visible" });
  // 안내문에 마이너스 설명
  if (!(await panel.innerText()).includes("마이너스(선사용)")) fail("안내문에 마이너스 설명 없음");
  // 사용 ≤ 부여: 배너 없음
  const banner = page.locator("[data-correct-minus-banner]");
  if (await banner.isVisible()) fail("사용≤부여인데 배너가 보임");
  await page.locator("[data-correct-grant]").fill("16");
  await page.locator("[data-correct-used]").fill("18");
  await page.waitForTimeout(200);
  if (!(await banner.isVisible())) fail("사용>부여인데 노란 배너가 없음");
  const remain = page.locator("[data-correct-remain]");
  const txt = (await remain.innerText()).replace(/\s/g, "");
  if (!txt.includes("-2일") || !txt.includes("선사용")) fail("미리보기 문구", txt);
  if (!(await remain.evaluate((el) => el.classList.contains("text-danger")))) fail("미리보기가 붉은색이 아님");
  await page.locator("[data-correct-reason]").fill("마이너스 확인");
  await Promise.all([page.waitForNavigation({ waitUntil: "domcontentloaded" }), page.locator("[data-correct-save]").click()]);
  const body = await page.innerText("body");
  if (!body.includes("수정했습니다")) fail("수정 완료 메시지 없음", page.url() + " " + body.slice(0, 300));
  const row = page.locator('[data-members] tr[data-user="' + uid + '"]');
  const cell = row.locator("[data-remain]");
  if (!(await cell.innerText()).includes("-2일")) fail("구성원 표에 -2일이 없음", await cell.innerText());
  if (!(await cell.evaluate((el) => el.classList.contains("text-danger")))) fail("구성원 표 -2일이 붉은색이 아님");
  if (!(await page.locator("[data-corrections]").innerText()).includes("선사용 2일 포함")) fail("이력에 선사용 표기 없음");
  console.log("OK 95-279");
} finally { await browser.close(); }
