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
  for (const width of [1280, 390]) {
    const context = await browser.newContext({ viewport: { width, height: 900 } });
    const u = new URL(base);
    await context.addCookies([{ name: "token", value: cookie, url: base }, { name: "token", value: cookie, domain: u.hostname, path: "/" }]);
    const page = await context.newPage();
    const css = []; page.on("response", (r) => { if (r.url().includes(".css")) css.push(r.status() + " " + r.url()); });
    await page.goto(base + "/leaves/team", { waitUntil: "domcontentloaded" });
    await page.waitForSelector("[data-team-leave]");
    // 머리글과 첫 본문 행의 왼쪽 시작선이 열마다 같다(어긋남 없음)
    const xs = await page.evaluate(() => {
      const t = document.querySelector("[data-team-leave]");
      const ths = [...t.querySelectorAll("thead th")];
      const tds = [...t.querySelectorAll("tbody tr:first-child td")];
      const pad = (el) => parseFloat(getComputedStyle(el).paddingLeft) || 0;
      return { n: [ths.length, tds.length], d: ths.map((th, i) => Math.abs(th.getBoundingClientRect().left + pad(th) - (tds[i].getBoundingClientRect().left + pad(tds[i])))), al: ths.map((th) => getComputedStyle(th).textAlign) };
    });
    if (xs.n[0] !== xs.n[1]) fail("열 수 불일치", JSON.stringify(xs));
    if (xs.d.some((v) => v > 1.5)) fail("머리글·본문 왼쪽선 어긋남 @" + width, JSON.stringify(xs));
    if (xs.al.some((a) => a !== "left" && a !== "start")) fail("th 정렬이 left 가 아님", JSON.stringify(xs) + " css=" + css.join(","));
    if (width >= 1024) {
      // 표가 카드 폭을 채운다
      const fill = await page.evaluate(() => { const t = document.querySelector("[data-team-leave]"); const cs = getComputedStyle(t); return t.getBoundingClientRect().width / t.parentElement.getBoundingClientRect().width + " w=" + cs.width + " layout=" + cs.tableLayout + " pw=" + t.parentElement.getBoundingClientRect().width + " disp=" + cs.display + " tag=" + t.outerHTML.slice(0, 160) + " parent=" + t.parentElement.className; }).then((r) => r);
      if (parseFloat(fill) < 0.98) fail("표가 카드 폭을 채우지 않음", fill);
    }
    const row = page.locator('[data-team-leave] tr[data-user="' + uid + '"]');
    const reserved = (await row.locator("[data-reserved]").innerText()).trim();
    if (reserved !== "3일") fail("예약 칸 값", reserved);
    if (!(await row.locator("[data-reserved]").getAttribute("title")).includes("승인 후 미도래 3일")) fail("예약 툴팁");
    const remain = (await row.locator("[data-remain]").innerText()).replace(/\s+/g, " ");
    if (!remain.includes("4일") || !remain.includes("사용 가능 1일") || remain.includes("예정")) fail("잔여 칸", remain);
    if (width <= 420) {
      const over = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
      if (over > 2) fail("모바일 가로 넘침", over);
    }
    await context.close();
  }
  console.log("OK 95-281");
} finally { await browser.close(); }
