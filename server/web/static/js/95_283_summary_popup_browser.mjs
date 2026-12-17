import { createRequire } from "node:module";
const require = createRequire(import.meta.url);
const base = process.env.BASE_URL, cookie = process.env.USER_COOKIE, today = process.env.TODAY;
if (!base || !cookie || !today) { console.error("env"); process.exit(1); }
async function launch() {
  const { chromium } = require("playwright");
  let last = null;
  for (const extra of [{ channel: "chrome" }, {}]) {
    try { return await chromium.launch(Object.assign({ headless: true }, extra)); } catch (e) { last = e; }
  }
  throw last;
}
function fail(m, x) { console.error(m, x || ""); process.exit(1); }
const visible = (page, sel) => page.locator(sel).first().evaluate((el) => !el.classList.contains("hidden") && getComputedStyle(el).display !== "none").catch(() => false);
const browser = await launch();
try {
  for (const range of ["", "&range=week", "&range=month"]) {
    const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
    const u = new URL(base);
    await context.addCookies([{ name: "token", value: cookie, url: base }, { name: "token", value: cookie, domain: u.hostname, path: "/" }]);
    const page = await context.newPage();
    await page.goto(base + "/workboard/board?view=summary&date=" + today + "&auto=0" + range, { waitUntil: "domcontentloaded" });
    await page.waitForSelector("[data-summary-card]");
    // 0건 행은 버튼이 아니다
    const zeroBtn = await page.evaluate(() => [...document.querySelectorAll("[data-summary-card] li")].filter((li) => /^\s*[^\d]*\s*0(\/0)?\s*$/.test(li.textContent.replace(/\s+/g, " ")) && li.querySelector("[data-summary-open]")).length);
    if (zeroBtn) fail("0건 행에 버튼이 있다", range);
    const scrollY0 = await page.evaluate(() => { window.scrollTo(0, 0); return window.scrollY; });
    const url0 = page.url();
    // 카드별 건수 버튼(행정/AS/정기점검)
    for (const kind of ["adm", "as", "mnt"]) {
      const btn = page.locator('[data-summary-open$="-' + kind + '"]').first();
      if (!(await btn.count())) { if (range === "") fail("건수 버튼 없음 " + kind); continue; }
      await btn.click();
      const pop = page.locator("[data-summary-pop]:not(.hidden)").first();
      await pop.waitFor();
      if (!(await page.evaluate(() => document.body.classList.contains("overflow-hidden")))) fail("배경 스크롤 잠금 안 됨");
      const link = pop.locator("[data-summary-link][data-embed]").first();
      if (!(await link.count())) fail("embed 링크 없음 " + kind);
      const listScroll = await pop.evaluate((el) => { el.scrollTop = 0; return el.scrollTop; });
      await link.click();
      const det = page.locator("[data-summary-detail]");
      await det.waitFor({ state: "visible" });
      const src = await page.locator("[data-summary-frame]").getAttribute("src");
      if (!src || !src.includes("embed=1")) fail("iframe src", src);
      if (!(await det.locator("[data-summary-fullopen]").getAttribute("href"))) fail("전체 화면 링크");
      if (kind === "adm") {
        const fr = page.frameLocator("[data-summary-frame]");
        await fr.locator("body").waitFor();
        if (await fr.locator("nav, [data-main-nav]").count()) fail("embed 안에 내비가 있다");
      }
      // z-index: 상세가 목록보다 위
      const z = await page.evaluate(() => [getComputedStyle(document.querySelector("[data-summary-pop]:not(.hidden)")).zIndex, getComputedStyle(document.querySelector("[data-summary-detail]")).zIndex].map(Number));
      if (!(z[1] > z[0])) fail("z-index", z.join(","));
      // ESC: 상세 먼저 → 목록 유지
      await page.keyboard.press("Escape");
      if (await visible(page, "[data-summary-detail]")) fail("ESC 로 상세가 안 닫힘");
      if (!(await visible(page, "[data-summary-pop]:not(.hidden)"))) fail("상세 닫을 때 목록까지 닫힘");
      if ((await page.locator("[data-summary-frame]").getAttribute("src")) !== null) fail("iframe src 비우지 않음");
      if ((await pop.evaluate((el) => el.scrollTop)) !== listScroll) fail("목록 스크롤 유지 안 됨");
      // 다시 열었다가 닫기 버튼으로
      await link.click(); await det.waitFor({ state: "visible" });
      await det.locator("[data-summary-detail-close]").click();
      if (!(await visible(page, "[data-summary-pop]:not(.hidden)"))) fail("닫기 버튼 후 목록 복귀 안 됨");
      // ESC → 목록 닫힘, 요약 그대로
      await page.keyboard.press("Escape");
      if (await page.locator("[data-summary-pop]:not(.hidden)").count()) fail("ESC 로 목록이 안 닫힘");
      if (await page.evaluate(() => document.body.classList.contains("overflow-hidden"))) fail("스크롤 잠금 해제 안 됨");
      if (page.url() !== url0) fail("URL 이 바뀜", page.url());
      if ((await page.evaluate(() => window.scrollY)) !== scrollY0) fail("요약 스크롤 변함");
    }
    // 배경 클릭으로 목록 닫기
    await page.locator("[data-summary-all]").first().click();
    await page.locator("[data-summary-pop]:not(.hidden)").first().waitFor();
    await page.mouse.click(5, 5);
    if (await page.locator("[data-summary-pop]:not(.hidden)").count()) fail("배경 클릭으로 안 닫힘");
    await context.close();
  }
  console.log("OK 95-283");
} finally { await browser.close(); }
