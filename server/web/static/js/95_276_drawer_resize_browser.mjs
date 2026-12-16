// 95-276: 사용자 관리 수정 패널 너비 조절 — 드래그·키보드·버튼·저장값·모바일·사인 유지.
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const base = process.env.BASE_URL, cookie = process.env.VISION_COOKIE;
const shotDir = process.env.SCREENSHOT_DIR || '.';
const name = process.env.USER_NAME;
const { chromium } = require('playwright');
let browser;
for (const extra of [{ channel: 'chrome' }, {}]) {
  try { browser = await chromium.launch(Object.assign({ headless: true }, extra)); break; } catch (e) { /* next */ }
}
if (!browser) { console.error('브라우저 실행 실패'); process.exit(1); }
let bad = 0;
const fail = (m) => { console.error('FAIL', m); bad++; };
const near = (a, b, tol = 2) => Math.abs(a - b) <= tol;
const host = new URL(base).hostname;

async function newPage(vp, opts = {}) {
  const ctx = await browser.newContext({ viewport: vp });
  await ctx.addCookies([{ name: 'token', value: cookie, domain: host, path: '/' }]);
  const page = await ctx.newPage();
  if (opts.blockStorage) {
    await page.addInitScript(() => {
      const boom = () => { throw new Error('blocked'); };
      Object.defineProperty(window, 'localStorage', { get: boom });
    });
  }
  const errs = [];
  page.on('pageerror', (e) => errs.push(String(e)));
  page.errs = errs;
  await page.goto(base + '/users', { waitUntil: 'networkidle' });
  return page;
}
const width = (page) => page.evaluate(() => document.getElementById('drawer').getBoundingClientRect().width);
const open = async (page) => { await page.locator(`button.edit-name[data-edit]`, { hasText: name }).first().click(); await page.waitForTimeout(350); };
async function drag(page, toX) {
  const b = await page.locator('#drawer-resize').boundingBox();
  const y = b.y + 200;
  await page.mouse.move(b.x + b.width / 2, y);
  await page.mouse.down();
  await page.mouse.move((b.x + toX) / 2, y, { steps: 4 });
  await page.mouse.move(toX, y, { steps: 4 });
  await page.mouse.up();
}

// 1) 데스크톱
let page = await newPage({ width: 1280, height: 900 });
if (await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1)) fail('닫힌 상태 가로 스크롤');
await open(page);
if (!near(await width(page), 430)) fail('기본 430 ' + await width(page));
await page.screenshot({ path: `${shotDir}/1-기본-1280.png` });
// 사인 그리기
const pad = await page.locator('#dSigPad').boundingBox();
await page.locator('#dSigPad').scrollIntoViewIfNeeded();
const pb = await page.locator('#dSigPad').boundingBox();
await page.mouse.move(pb.x + 20, pb.y + 20); await page.mouse.down();
await page.mouse.move(pb.x + 80, pb.y + 60, { steps: 5 }); await page.mouse.move(pb.x + 120, pb.y + 30, { steps: 5 }); await page.mouse.up();
const sig1 = await page.evaluate(() => document.getElementById('dSigPad').toDataURL());
// 최대(왼쪽 끝으로)
await page.locator('#drawer').evaluate((d) => d.scrollTo(0, 0));
await drag(page, 0);
const wMax = await width(page);
if (!near(wMax, 960)) fail('최대 960 ' + wMax);
await page.screenshot({ path: `${shotDir}/2-최대-1280.png` });
await drag(page, 1279);
const wMin = await width(page);
if (!near(wMin, 360)) fail('최소 360 ' + wMin);
await page.screenshot({ path: `${shotDir}/3-최소-1280.png` });
const sig2 = await page.evaluate(() => document.getElementById('dSigPad').toDataURL());
if (sig1 !== sig2) fail('리사이즈 중 사인이 지워졌다');
// 버튼
await page.click('[data-drawer-w="720"]');
if (!near(await width(page), 720)) fail('넓게 720');
if ((await page.getAttribute('[data-drawer-w="720"]', 'aria-pressed')) !== 'true') fail('넓게 강조');
await page.click('[data-drawer-w="430"]');
if (!near(await width(page), 430)) fail('기본 430 버튼');
await page.click('[data-drawer-w="360"]');
if (!near(await width(page), 360)) fail('좁게 360');
// 키보드
await page.focus('#drawer-resize');
await page.keyboard.press('ArrowLeft');
if (!near(await width(page), 380)) fail('← +20 ' + await width(page));
await page.keyboard.press('Shift+ArrowLeft');
if (!near(await width(page), 460)) fail('Shift+← +80 ' + await width(page));
await page.keyboard.press('ArrowRight');
if (!near(await width(page), 440)) fail('→ -20 ' + await width(page));
// 더블클릭 복원
await page.locator('#drawer-resize').dblclick();
if (!near(await width(page), 430)) fail('더블클릭 430');
// 저장값 유지
await page.click('[data-drawer-w="720"]');
await page.reload({ waitUntil: 'networkidle' });
await open(page);
if (!near(await width(page), 720)) fail('새로고침 후 720 유지 ' + await width(page));
// 범위 밖 저장값 보정
await page.evaluate(() => localStorage.setItem('users.drawerW', '99999'));
await page.reload({ waitUntil: 'networkidle' }); await open(page);
if (!near(await width(page), 960)) fail('범위 밖 보정 ' + await width(page));
await page.evaluate(() => localStorage.setItem('users.drawerW', 'abc'));
await page.reload({ waitUntil: 'networkidle' }); await open(page);
if (!near(await width(page), 430)) fail('잘못된 값은 기본 ' + await width(page));
// 창 크기 줄이면 재보정
await page.evaluate(() => localStorage.setItem('users.drawerW', '900'));
await page.reload({ waitUntil: 'networkidle' }); await open(page);
await page.setViewportSize({ width: 800, height: 900 });
if (!(await width(page) <= 800 * 0.9 + 2)) fail('창 resize 재보정 ' + await width(page));
await page.setViewportSize({ width: 1280, height: 900 });
// 닫기/ESC/스크림/취소 유지
await page.click('#dClose'); await page.waitForTimeout(300);
if ((await page.evaluate(() => document.getElementById('drawer').style.transform)) !== 'translateX(100%)') fail('닫기');
await open(page); await page.click('#scrim', { position: { x: 5, y: 300 } }); await page.waitForTimeout(300);
if ((await page.evaluate(() => document.getElementById('drawer').style.transform)) !== 'translateX(100%)') fail('스크림 닫기');
await open(page); await page.click('#dCancel'); await page.waitForTimeout(300);
if ((await page.evaluate(() => document.getElementById('drawer').style.transform)) !== 'translateX(100%)') fail('취소');
// 저장
await open(page);
await page.fill('#dName', name + '수정');
await Promise.all([page.waitForNavigation(), page.locator('#edit-form button[type=submit]').last().click()]);
{ const bt = await page.innerText('body'); if (!bt.includes(name + '수정')) fail('저장 후 이름 반영 url=' + page.url() + ' ' + bt.slice(0, 300).split('\n').join(' ')); }
if (page.errs.length) fail('페이지 오류 ' + page.errs.join('|'));
await page.context().close();

// 2) localStorage 차단
page = await newPage({ width: 1280, height: 900 }, { blockStorage: true });
await open(page);
if (!near(await width(page), 430)) fail('저장소 차단 시 기본값 ' + await width(page));
await page.click('[data-drawer-w="720"]');
if (!near(await width(page), 720)) fail('저장소 차단이어도 버튼은 동작');
if (page.errs.length) fail('저장소 차단 오류 ' + page.errs.join('|'));
await page.context().close();

// 3) 모바일 390
page = await newPage({ width: 390, height: 844 });
if (await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1)) fail('390 닫힌 상태 가로 스크롤');
await open(page);
if (await page.locator('#drawer-resize').isVisible()) fail('모바일에서 핸들이 보인다');
if (await page.locator('[data-drawer-widths]').isVisible()) fail('모바일에서 너비 버튼이 보인다');
if (!near(await width(page), 390 * 0.94, 3)) fail('모바일 94vw ' + await width(page));
await page.screenshot({ path: `${shotDir}/4-모바일-390.png` });
await page.context().close();
await browser.close();
process.exit(bad ? 1 : 0);
