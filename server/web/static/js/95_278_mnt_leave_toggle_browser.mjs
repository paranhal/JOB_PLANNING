import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const base = process.env.BASE_URL;
const cookie = process.env.AUTH_COOKIE;
const plan = process.env.PLAN_ID;
const openID = process.env.OPEN_VISIT;
if (!base || !cookie || !plan) {
  console.error("BASE_URL/AUTH_COOKIE/PLAN_ID 없음");
  process.exit(1);
}

async function launch() {
  const { chromium } = require("playwright");
  let last = null;
  for (const extra of [{ channel: "chrome" }, {}]) {
    try { return await chromium.launch(Object.assign({ headless: true }, extra)); } catch (e) { last = e; }
  }
  throw last;
}
function fail(msg, extra) { console.error(msg, extra || ""); process.exit(1); }

const cal = base + "/maintenance/" + plan + "?view=calendar&month=8";

async function open(browser, viewport, init) {
  const context = await browser.newContext({ viewport });
  const u = new URL(base);
  await context.addCookies([
    { name: "token", value: cookie, url: base },
    { name: "token", value: cookie, domain: u.hostname, path: "/" },
  ]);
  if (init) await context.addInitScript(init);
  const page = await context.newPage();
  return { context, page };
}
async function load(page, url) {
  await page.goto(url || cal, { waitUntil: "domcontentloaded" });
  await page.evaluate(() => { const x = document.querySelector("#login-briefing-modal .brief-x"); if (x) x.click(); });
  await page.waitForSelector("#mnt-leave-toggle", { timeout: 15000 });
  await page.waitForSelector("#mnt-cal-grid [data-visit-id]", { timeout: 15000 });
}
// 보이는 연차 블록 수 / 점검 칩 수 / 「외 N건」 버튼 수
const stat = (page) => page.evaluate(() => {
  const vis = (el) => !!(el.offsetParent || el.getClientRects().length) && getComputedStyle(el).display !== "none";
  return {
    leaves: [...document.querySelectorAll("[data-mnt-leaves]")].filter(vis).length,
    leafTotal: document.querySelectorAll("[data-mnt-leaves]").length,
    chips: [...document.querySelectorAll("#mnt-cal-grid [data-visit-id]")].filter(vis).length,
    more: [...document.querySelectorAll("#mnt-cal-grid button")].filter((b) => /^외 \d+건/.test(b.textContent.trim()) && vis(b)).length,
    checked: document.getElementById("mnt-leave-toggle").checked,
    hideCls: document.getElementById("mnt_calendar").classList.contains("mnt-hide-leaves"),
    stored: (() => { try { return localStorage.getItem("mnt.showLeaves"); } catch (e) { return "ERR"; } })(),
  };
});

const browser = await launch();
try {
  const { page } = await open(browser, { width: 1280, height: 900 });
  await load(page);
  const s0 = await stat(page);
  if (!s0.checked || s0.leaves < 1 || s0.hideCls) fail("기본값이 보기가 아님", JSON.stringify(s0));
  if (s0.chips < 1) fail("칩 없음", JSON.stringify(s0));

  // 해제 → 연차만 숨김, 점검 칩/외 N건 유지
  await page.locator('label[for="mnt-leave-toggle"]').click();
  const s1 = await stat(page);
  if (s1.checked || s1.leaves !== 0 || !s1.hideCls) fail("해제 후 연차가 보임", JSON.stringify(s1));
  if (s1.leafTotal !== s0.leafTotal) fail("연차 DOM 이 사라짐(숨김만 해야 함)", JSON.stringify(s1));
  if (s1.chips !== s0.chips || s1.more !== s0.more) fail("점검 칩/외 N건이 변함", JSON.stringify([s0, s1]));
  if (s1.stored !== "0") fail("localStorage 저장 안 됨", JSON.stringify(s1));

  // 재체크 → 복원
  await page.locator("#mnt-leave-toggle").check();
  const s2 = await stat(page);
  if (!s2.checked || s2.leaves !== s0.leaves || s2.hideCls || s2.stored !== "1") fail("재체크 복원 실패", JSON.stringify(s2));

  // 다시 해제 후: 새로고침 / 월 이동 / 날짜 클릭 / 드래그 뒤에도 유지
  await page.locator("#mnt-leave-toggle").uncheck();
  await page.reload({ waitUntil: "domcontentloaded" });
  await page.waitForSelector("#mnt-leave-toggle");
  const s3 = await stat(page);
  if (s3.checked || s3.leaves !== 0) fail("새로고침 후 상태 유지 실패", JSON.stringify(s3));

  await page.goto(base + "/maintenance/" + plan + "?view=calendar&month=9", { waitUntil: "domcontentloaded" });
  await page.waitForSelector("#mnt-leave-toggle");
  if ((await stat(page)).checked) fail("월 이동 후 체크가 복원됨");
  await page.goto(cal, { waitUntil: "domcontentloaded" });
  await page.waitForSelector("#mnt-cal-grid [data-visit-id]");

  await page.locator('#mnt-cal-grid .mnt-cal-cell[data-date="2026-08-13"]').click();
  const s4 = await stat(page);
  if (s4.checked || s4.leaves !== 0 || !s4.hideCls) fail("날짜 클릭 후 상태 유지 실패", JSON.stringify(s4));

  const drag = await page.evaluate(async (vid) => {
    const from = document.querySelector('#mnt-cal-grid [data-visit-id="' + vid + '"]')?.getAttribute("data-date") || "";
    if (!window.MntCalendarDnd) return { ok: false, why: "no-api" };
    const r = await window.MntCalendarDnd.commitDrop(vid, "2026-08-14", from);
    return { ok: !!(r && (r.ok || r.skipped || r.locked)) };
  }, openID);
  if (!drag.ok) fail("드래그 이동 실패", JSON.stringify(drag));
  await page.waitForTimeout(800);
  const s5 = await stat(page);
  if (s5.checked || s5.leaves !== 0 || !s5.hideCls) fail("드래그 후 상태 유지 실패", JSON.stringify(s5));
  // htmx:afterSwap 재적용(캘린더 DOM 교체 시뮬레이션)
  await page.evaluate(() => {
    document.getElementById("mnt_calendar").classList.remove("mnt-hide-leaves");
    document.getElementById("mnt-leave-toggle").checked = true;
    document.dispatchEvent(new Event("htmx:afterSwap"));
  });
  const s6 = await stat(page);
  if (s6.checked || s6.leaves !== 0) fail("afterSwap 재적용 실패", JSON.stringify(s6));

  // localStorage 차단 → 기본값(보기), 토글은 세션 안에서만 동작·오류 없음
  const blocked = await open(browser, { width: 1280, height: 900 }, () => {
    const boom = () => { throw new Error("blocked"); };
    Object.defineProperty(window, "localStorage", { get: boom });
  });
  const errs = [];
  blocked.page.on("pageerror", (e) => errs.push(String(e.stack || e)));
  await load(blocked.page);
  const b0 = await stat(blocked.page).catch(() => null);
  // stat 의 stored 는 ERR 로 잡힌다
  if (!b0 || !b0.checked || b0.leaves < 1) fail("저장소 차단 시 기본값이 보기가 아님", JSON.stringify(b0));
  await blocked.page.locator("#mnt-leave-toggle").uncheck();
  const b1 = await stat(blocked.page);
  if (b1.leaves !== 0) fail("저장소 차단에서도 토글은 동작해야 함", JSON.stringify(b1));
  // 다른 스크립트의 저장소 접근 오류는 이 기능과 무관하다. 연차 토글 스크립트에서 난 오류만 본다.
  const mine = errs.filter((x) => x.includes("mnt_leave_toggle"));
  if (mine.length) fail("저장소 차단에서 토글 스크립트 오류", mine.join("|"));

  // 모바일 폭: 범례 줄바꿈, 가로 넘침 없음
  const mob = await open(browser, { width: 360, height: 800 });
  await load(mob.page);
  const m = await mob.page.evaluate(() => {
    const lg = document.querySelector("[data-mnt-legend]");
    const r = lg.getBoundingClientRect();
    const kids = [...lg.children].map((c) => c.getBoundingClientRect());
    return {
      overflow: document.documentElement.scrollWidth - window.innerWidth,
      inView: r.right <= window.innerWidth + 1 && r.left >= -1,
      rows: new Set(kids.map((k) => Math.round(k.top))).size,
      labelClickable: (() => { const l = document.querySelector("[data-mnt-leave-label]").getBoundingClientRect(); return l.width > 40 && l.height >= 14; })(),
    };
  });
  if (m.overflow > 8 || !m.inView || !m.labelClickable) fail("모바일 범례 넘침", JSON.stringify(m));
  console.log("OK 95-278", JSON.stringify({ desktop: s0, mobile: m }));
} finally {
  await browser.close();
}
