// 95-260: 기술 계정으로 담당자 관리·이력이 열리고, vsadmin 권한 화면에 「담당자」 그룹이 보인다. 1280/390.
import { createRequire } from 'node:module';
import fs from 'node:fs';
import path from 'node:path';
const require = createRequire(import.meta.url);
const base = process.env.BASE_URL, tech = process.env.TECH_COOKIE, vis = process.env.VISION_COOKIE;
const accounts = [['tech', tech], ['sales', process.env.SALES_COOKIE], ['support', process.env.SUPPORT_COOKIE]];
const shotDir = process.env.SCREENSHOT_DIR || '.';
if (!base || !tech || !vis || !process.env.SALES_COOKIE || !process.env.SUPPORT_COOKIE) { console.error('env'); process.exit(1); }
async function launch() {
  const { chromium } = require('playwright'); let last = null;
  for (const extra of [{ channel: 'chrome' }, {}]) { try { return await chromium.launch(Object.assign({ headless: true }, extra)); } catch (e) { last = e; } }
  throw last;
}
const errors = [];
function fail(m, x) { console.error('FAIL:', m, x === undefined ? '' : JSON.stringify(x), errors.length ? 'pageerrors=' + JSON.stringify(errors) : ''); process.exit(1); }
function ok(c, m, x) { if (!c) fail(m, x); }
fs.mkdirSync(shotDir, { recursive: true });
const browser = await launch();
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 8);
async function ctxFor(cookie, vp) {
  const context = await browser.newContext({ viewport: vp });
  const u = new URL(base);
  await context.addCookies([{ name: 'token', value: cookie, url: base }, { name: 'token', value: cookie, domain: u.hostname, path: '/' }]);
  const page = await context.newPage();
  page.on('pageerror', (e) => errors.push(e.message));
  return { context, page };
}
for (const [label, vp] of [['1280', { width: 1280, height: 900 }], ['390', { width: 390, height: 844 }]]) {
  for (const [who, cookie] of accounts) {
  const { context, page } = await ctxFor(cookie, vp);
  for (const [name, url, head] of [['contacts', '/contacts', '담당자 관리'], ['history', '/contact-history', '담당자']]) {
    const r = await page.goto(base + url, { waitUntil: 'networkidle' });
    ok(r.status() === 200, name + ' 상태', [r.status(), r.url()]);
    const body = await page.innerText('body');
    ok(!body.includes('권한이 없습니다'), name + ' 권한 오류 문구');
    ok(body.includes(head), name + ' 제목', head);
    ok(await noOverflow(page), name + ' 가로 넘침 ' + label);
    await page.screenshot({ path: path.join(shotDir, `${who}-${name}-${label}.png`), fullPage: true });
  }
  await context.close();
  }
}
{
  const { context, page } = await ctxFor(vis, { width: 1280, height: 900 });
  await page.goto(base + '/admin/permissions?tab=work', { waitUntil: 'networkidle' });
  const body = await page.innerText('body');
  ok(body.includes('담당자 조회') && body.includes('담당자 등록') && body.includes('담당자 수정'), '권한 화면 담당자 그룹');
  const loc = page.getByText('담당자 조회').first();
  await loc.scrollIntoViewIfNeeded();
  await page.screenshot({ path: path.join(shotDir, 'permissions-contact-1280.png') });
  await context.close();
}
{
  const { context, page } = await ctxFor(vis, { width: 390, height: 844 });
  await page.goto(base + '/admin/permissions?tab=work', { waitUntil: 'networkidle' });
  const loc = page.getByText('담당자 조회').first();
  await loc.scrollIntoViewIfNeeded();
  await page.screenshot({ path: path.join(shotDir, 'permissions-contact-390.png') });
  await context.close();
}
await browser.close();
console.log('95_260_contacts_browser.mjs ok');
