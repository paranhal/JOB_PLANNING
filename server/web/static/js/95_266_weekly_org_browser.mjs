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
const context = await browser.newContext({ viewport: { width: 1280, height: 1000 } });
await context.addCookies([{ name: 'token', value: cookie, url: base }, { name: 'token', value: cookie, domain: u.hostname, path: '/' }]);
const page = await context.newPage();
const errs = [];
page.on('pageerror', (e) => errs.push(String(e)));
const url = `${base}/stats/company-weekly?week=2026-08-17&org=O05`;
await page.goto(url, { waitUntil: 'networkidle' });
const before = page.locator('[data-weekly-unassigned]');
if (!(await before.isVisible())) fail('미배정 영역이 없다');
const foreign = page.locator('[data-weekly-foreign-add] button').first();
if (!(await foreign.count())) fail('타 조직 사업 행 추가 버튼이 없다');
await page.evaluate(() => document.querySelectorAll('details').forEach((d) => { d.open = true; }));
await page.screenshot({ path: path.join(shotDir, 'support-org-before-1280.png'), fullPage: true });
await foreign.click();
await page.waitForLoadState('networkidle');
await page.evaluate(() => document.querySelectorAll('details').forEach((d) => { d.open = true; }));
const unl = page.locator('[data-weekly-unlinked-add] button').first();
if (await unl.count()) { await unl.click(); await page.waitForLoadState('networkidle'); }
const body = (await page.locator('body').innerText()).replace(/\s+/g, ' ');
if (!body.includes('01 미디어사업') || !body.includes('02 기타 업무') || (body.match(/행정\/지원 업무 완료 1건/g) || []).length < 2) fail('행 추가 후 지원 업무가 행에 없다', body.slice(500, 1500));
if (body.includes('SI행정업무')) fail('타 조직 업무가 보인다');
await page.screenshot({ path: path.join(shotDir, 'support-org-after-1280.png'), fullPage: true });
if (errs.length) fail('JS 오류', errs.join('\n'));
await browser.close();
console.log('ok');
