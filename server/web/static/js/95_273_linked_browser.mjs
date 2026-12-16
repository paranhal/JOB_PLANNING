// 95-273: 비전관리자가 조직관리자 계정에 실제 사용자를 연결 → 결재란이 바뀌고, 해제하면 되돌아오는지 화면으로 확인.
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const base = process.env.BASE_URL;
const vision = process.env.VISION_COOKIE;
const docPath = process.env.DOC_PATH;
const acctName = process.env.ACCT_NAME;
const realName = process.env.REAL_NAME;
const shotDir = process.env.SCREENSHOT_DIR || '.';
const { chromium } = require('playwright');
let browser;
for (const extra of [{ channel: 'chrome' }, {}]) {
  try { browser = await chromium.launch(Object.assign({ headless: true }, extra)); break; } catch (e) { /* next */ }
}
if (!browser) { console.error('브라우저 실행 실패'); process.exit(1); }
let bad = 0;
const fail = (m) => { console.error('FAIL', m); bad++; };
const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
const u = new URL(base);
await context.addCookies([{ name: 'token', value: vision, domain: u.hostname, path: '/' }]);
const page = await context.newPage();

async function stampText() {
  await page.goto(base + docPath, { waitUntil: 'networkidle' });
  return await page.evaluate(() => document.body.innerText);
}
async function shot(name, vp) {
  if (vp) await page.setViewportSize(vp);
  await page.screenshot({ path: `${shotDir}/${name}.png`, fullPage: true });
}
async function panelShot(name) {
  await page.locator('#wLink').scrollIntoViewIfNeeded();
  await page.screenshot({ path: `${shotDir}/${name}.png` });
}
async function openPanel() {
  await page.goto(base + '/users', { waitUntil: 'networkidle' });
  await page.locator(`button.edit-name[data-edit]`, { hasText: acctName }).first().click();
  await page.waitForSelector('#dLink', { state: 'visible' });
}
async function save() {
  await Promise.all([page.waitForNavigation(), page.locator('#edit-form button[type=submit]').last().click()]);
}

// 전: 연결 없음 → 계정 이름
let t = await stampText();
if (!t.includes(acctName)) fail('연결 전에는 계정 이름이 승인란에 있어야 한다');
await shot('before-승인란-1280');

// 연결
await openPanel();
await panelShot('after-편집패널-연결상자-1280');
await page.selectOption('#dLink', { label: realName });
await panelShot('after-편집패널-선택-1280');
await save();
await page.goto(base + '/users', { waitUntil: 'networkidle' });
if (!(await page.content()).includes('실제 사용자: ' + realName)) fail('목록 보조 표시');
await shot('after-사용자목록-1280');

t = await stampText();
if (!t.includes(realName)) fail('연결 후 승인란에 연결 사용자 이름');
await shot('after-승인란-1280');
await shot('after-승인란-390', { width: 390, height: 844 });
if (await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1)) fail('390px 가로 스크롤');
await page.setViewportSize({ width: 1280, height: 900 });

// 편집 패널 390
await page.setViewportSize({ width: 390, height: 844 });
await openPanel();
await panelShot('after-편집패널-390');
await page.setViewportSize({ width: 1280, height: 900 });

// 해제
await openPanel();
await page.selectOption('#dLink', '');
await save();
t = await stampText();
if (t.includes(realName) || !t.includes(acctName)) fail('해제 후 이전 동작');
await shot('after-해제후-승인란-1280');

// 일반 등급으로 바꾸면 연결 상자가 숨겨진다
await openPanel();
await page.locator('input[name=admin_grade][value=none]').check();
if (await page.locator('#wLink').isVisible()) fail('조직관리자가 아니면 연결 상자가 숨겨져야 한다');
await browser.close();
process.exit(bad ? 1 : 0);
