import { createRequire } from 'node:module';
import path from 'node:path';

const require = createRequire(import.meta.url);
const base = process.env.BASE_URL;
const cookie = process.env.ORG_COOKIE;
const shotDir = process.env.SCREENSHOT_DIR || '.';
if (!base || !cookie) { console.error('env'); process.exit(1); }
async function launch() {
  const { chromium } = require('playwright');
  let last = null;
  for (const extra of [{ channel: 'chrome' }, {}]) {
    try { return await chromium.launch(Object.assign({ headless: true }, extra)); } catch (e) { last = e; }
  }
  throw last;
}
function fail(msg, extra) { console.error(msg, extra || ''); process.exit(1); }
const browser = await launch();
const u = new URL(base);
async function open(width, height) {
  const context = await browser.newContext({ viewport: { width, height } });
  await context.addCookies([{ name: 'token', value: cookie, url: base }, { name: 'token', value: cookie, domain: u.hostname, path: '/' }]);
  const page = await context.newPage();
  page.errs = [];
  page.on('pageerror', (e) => page.errs.push(String(e)));
  await page.goto(`${base}/stats/company-weekly?week=2026-08-17&org=O02`, { waitUntil: 'networkidle' });
  return page;
}
async function flow(page, tag) {
  const kpi = page.locator('[data-weekly-kpi="사업 업무"]');
  await kpi.locator('[data-weekly-kpi-toggle]').click();
  const modal = kpi.locator('[data-weekly-kpi-modal]');
  await page.waitForTimeout(500); if (!(await modal.isVisible())) { await page.screenshot({ path: path.join(shotDir, 'dbg.png') }); fail('사업 업무 팝업이 열리지 않는다', page.errs.join(';') + ' alpine=' + (await page.evaluate(() => typeof window.Alpine))); }
  const chip = await modal.locator('[data-weekly-kpi-carry]').count();
  if (chip < 1) fail('이월(지연) 칩이 없다');
  await page.screenshot({ path: path.join(shotDir, `popup-list-${tag}.png`) });
  const carry = modal.locator('[data-weekly-kpi-project]', { hasText: '이월만있는사업' });
  await carry.click();
  const sub = kpi.locator('[data-weekly-kpi-sub]:visible');
  await sub.first().waitFor({ state: 'visible' });
  const rows = await sub.locator('[data-weekly-kpi-rows] tr').count();
  const countTxt = await sub.locator('h3 span').first().innerText();
  if (String(rows) + '건' !== countTxt.trim()) fail('건수와 행 수가 다르다', `${countTxt} / ${rows}`);
  const link = sub.locator('[data-weekly-kpi-row-link]').first();
  const href = await link.getAttribute('href');
  if (!href || !href.includes('T-CARRY')) fail('행이 업무 상세로 연결되지 않는다', href);
  await page.screenshot({ path: path.join(shotDir, `popup-rows-${tag}.png`) });
  const over = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  return { href, over };
}
let page = await open(1280, 900);
const d = await flow(page, '1280');
// 행 클릭 → 업무 상세 주소로 이동
const nav = page.waitForURL(/T-CARRY/, { timeout: 5000 });
await page.locator('[data-weekly-kpi-sub]:visible [data-weekly-kpi-row-link]').first().click();
await nav.catch(() => fail('행 클릭 후 업무 상세로 이동하지 않았다', page.url()));
if (page.errs.length) fail('JS 오류', page.errs.join('\n'));
page = await open(390, 800);
const m = await flow(page, '390');
if (m.over > 1) fail('모바일 가로 스크롤', String(m.over));
await browser.close();
console.log('ok');
