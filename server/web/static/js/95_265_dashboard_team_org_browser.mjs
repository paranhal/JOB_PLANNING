import { createRequire } from 'node:module';
import path from 'node:path';

const require = createRequire(import.meta.url);
const base = process.env.BASE_URL;
const cookie = process.env.LIB_COOKIE;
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
const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
await context.addCookies([{ name: 'token', value: cookie, url: base }, { name: 'token', value: cookie, domain: u.hostname, path: '/' }]);
const page = await context.newPage();
const errs = [];
page.on('pageerror', (e) => errs.push(String(e)));
await page.goto(`${base}/`, { waitUntil: 'networkidle' });
const card = page.locator('div:has(> div > h3:has-text("팀 전체 · 지연"))').first();
if (!(await card.isVisible())) fail('팀 전체 · 지연 카드가 없다');
const txt = (await card.innerText()).replace(/\s+/g, ' ');
if (!txt.includes('도서관지연업무ZZ')) fail('도서관 업무가 없다', txt);
if (txt.includes('SI지연업무ZZ') || txt.includes('SI담당C') || txt.includes('미디어')) fail('타 조직 업무가 보인다', txt);
await card.screenshot({ path: path.join(shotDir, 'dashboard-team-delayed-1280.png') });
const body = await page.locator('body').innerText();
if (body.includes('SI지연업무ZZ') || body.includes('SI담당C')) fail('화면 어딘가에 SI 업무가 보인다');
if (errs.length) fail('JS 오류', errs.join('\n'));
await browser.close();
console.log('ok');
