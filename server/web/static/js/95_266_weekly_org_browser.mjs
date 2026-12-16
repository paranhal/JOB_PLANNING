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
await page.evaluate(() => document.querySelectorAll('details').forEach((d) => { d.open = true; }));
await page.screenshot({ path: path.join(shotDir, 'support-org-before-1280.png'), fullPage: true });
const body = (await page.locator('body').innerText()).replace(/\s+/g, ' ');
if (!body.includes('사업관리지원업무') || !body.includes('사업없는일업무')) fail('자동 가상 행에 지원 업무가 없다', body.slice(500, 1500));
if (body.includes('SI행정업무')) fail('타 조직 업무가 보인다');
await page.screenshot({ path: path.join(shotDir, 'support-org-after-1280.png'), fullPage: true });
if (errs.length) fail('JS 오류', errs.join('\n'));
await browser.close();
console.log('ok');
