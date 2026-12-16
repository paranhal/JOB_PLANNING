// 95-275: 사용자 관리 일괄 삭제 — 체크 → 삭제 → 패널 → 취소 → 다시 → 확정. 테스트 계정만 쓴다.
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const base = process.env.BASE_URL, cookie = process.env.VISION_COOKIE;
const shotDir = process.env.SCREENSHOT_DIR || '.';
const names = (process.env.USERS || '').split(',');
const { chromium } = require('playwright');
let browser;
for (const extra of [{ channel: 'chrome' }, {}]) {
  try { browser = await chromium.launch(Object.assign({ headless: true }, extra)); break; } catch (e) { /* next */ }
}
if (!browser) { console.error('브라우저 실행 실패'); process.exit(1); }
let bad = 0;
const fail = (m) => { console.error('FAIL', m); bad++; };
const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 } });
await ctx.addCookies([{ name: 'token', value: cookie, domain: new URL(base).hostname, path: '/' }]);
const page = await ctx.newPage();
await page.goto(base + '/users', { waitUntil: 'networkidle' });
const panel = page.locator('#bulk-del-panel');
if (await panel.isVisible()) fail('처음엔 패널이 닫혀 있어야 한다');
for (const n of names) await page.locator(`tr[data-user="${n}"] .row-ck`).check();
await page.screenshot({ path: `${shotDir}/1-선택줄-삭제버튼-1280.png` });
// 순서: 삭제 → 선택 해제
const order = await page.evaluate(() => { const d = document.getElementById('bulk-delete'), c = document.getElementById('bulk-clear'); return d.compareDocumentPosition(c) & Node.DOCUMENT_POSITION_FOLLOWING ? 'ok' : 'bad'; });
if (order !== 'ok') fail('삭제 버튼이 선택 해제 앞이어야 한다');
await page.click('#bulk-delete');
if (!(await panel.isVisible())) fail('패널이 열려야 한다');
if ((await page.textContent('#bulkDelN')).trim() !== String(names.length)) fail('패널 인원');
const items = await page.locator('#bulkDelList li').allTextContents();
if (items.length !== names.length) fail('패널 목록 ' + items.join('|'));
await page.screenshot({ path: `${shotDir}/2-확인패널-1280.png` });
// 선택을 하나 풀면 패널도 갱신
await page.locator(`tr[data-user="${names[1]}"] .row-ck`).uncheck();
if ((await page.textContent('#bulkDelN')).trim() !== '1') fail('선택 변경 시 패널 인원 갱신');
await page.locator(`tr[data-user="${names[1]}"] .row-ck`).check();
// 취소
await page.click('#bulk-del-cancel');
if (await panel.isVisible()) fail('취소하면 패널이 닫힌다');
// 선택 0명이면 패널도 닫힌다
await page.click('#bulk-delete');
await page.click('#bulk-clear');
if (await panel.isVisible()) fail('선택 0명이면 패널을 닫는다');
// 다시 선택 → 확정
for (const n of names) await page.locator(`tr[data-user="${n}"] .row-ck`).check();
await page.click('#bulk-delete');
await page.fill('#bulk-del-panel input[name=vision_password]', process.env.PW);
await page.fill('#bulk-del-panel input[name=reason]', '브라우저 확인');
await page.screenshot({ path: `${shotDir}/3-입력-1280.png` });
await Promise.all([page.waitForNavigation(), page.click('#bulk-del-confirm')]);
const body = await page.innerText('body');
if (!body.includes(`${names.length}명 삭제했습니다.`)) fail('완료 안내 ' + body.slice(0, 200));
await page.screenshot({ path: `${shotDir}/4-완료-1280.png` });
// 390px
await page.setViewportSize({ width: 390, height: 844 });
await page.goto(base + '/users', { waitUntil: 'networkidle' });
await page.locator('.row-ck').first().check();
await page.click('#bulk-delete');
await page.screenshot({ path: `${shotDir}/5-패널-390.png` });
await browser.close();
process.exit(bad ? 1 : 0);
