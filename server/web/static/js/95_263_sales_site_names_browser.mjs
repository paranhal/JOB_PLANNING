import { createRequire } from 'node:module';
import path from 'node:path';

const require = createRequire(import.meta.url);
const base = process.env.BASE_URL;
const cookie = process.env.ADMIN_COOKIE;
const salesID = process.env.SALES_ID;
const shotDir = process.env.SCREENSHOT_DIR || '.';
if (!base || !cookie || !salesID) { console.error('env'); process.exit(1); }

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
for (const [w, h, tag] of [[1280, 900, '1280'], [390, 844, '390']]) {
  const context = await browser.newContext({ viewport: { width: w, height: h } });
  const u = new URL(base);
  await context.addCookies([
    { name: 'token', value: cookie, url: base },
    { name: 'token', value: cookie, domain: u.hostname, path: '/' },
  ]);
  const page = await context.newPage();
  const errs = [];
  page.on('pageerror', (e) => errs.push(String(e)));
  await page.goto(base + '/sales/' + salesID, { waitUntil: 'networkidle' });
  await page.waitForSelector('[data-sales-sites]');
  const names = await page.locator('[data-site-row] [data-site-name]').allInnerTexts();
  if (names.length === 0) fail('행이 없다');
  for (const n of names) {
    if (/^\s*C\d{3}-\d{2}-\d{3}/.test(n)) fail('기관명 대신 번호', n);
    if (n.includes('기관 정보 없음')) fail('정상 고객이 정보 없음', n);
    if (!n.includes('힣대상도서관')) fail('기관명이 아님', n);
  }
  if (await page.locator('[data-site-missing]').count()) fail('missing 표시');
  if (!(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 8))) fail('가로 넘침 ' + tag);
  await page.locator('[data-sales-sites]').scrollIntoViewIfNeeded();
  await page.screenshot({ path: path.join(shotDir, `sales-sites-names-${tag}.png`), fullPage: false });
  if (errs.length) fail('JS 오류', errs.join('\n'));
  console.log(tag, 'rows', names.length, 'first', names[0].replace(/\s+/g, ' '));
  await context.close();
}
await browser.close();
