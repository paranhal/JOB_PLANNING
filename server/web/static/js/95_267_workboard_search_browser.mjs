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
async function newPage(width, height) {
  const context = await browser.newContext({ viewport: { width, height } });
  await context.addCookies([{ name: 'token', value: cookie, url: base }, { name: 'token', value: cookie, domain: u.hostname, path: '/' }]);
  const page = await context.newPage();
  page.errs = [];
  page.on('pageerror', (e) => page.errs.push(String(e)));
  return page;
}

// ---- 데스크톱 1280 ----
let page = await newPage(1280, 900);
await page.goto(`${base}/workboard/board?view=month&date=2026-10-19&auto=0`, { waitUntil: 'networkidle' });
const input = page.locator('[data-board-search-input]');
if (!(await input.isVisible())) fail('검색 입력이 보이지 않는다');
await input.fill('페이지업무0');
await Promise.all([page.waitForLoadState('networkidle'), input.press('Enter')]);
if (!page.url().includes('q=')) fail('검색어가 URL 에 없다', page.url());
const bar = page.locator('[data-board-search-bar]');
if (!(await bar.isVisible())) fail('검색 결과 막대가 없다');
await page.screenshot({ path: path.join(shotDir, 'board-search-1280.png') });
const clearHref = await page.locator('[data-board-search-clear]').getAttribute('href');
if (clearHref.includes('q=')) fail('필터 해제 링크에 q', clearHref);

// 전체 기간에서 찾기
await Promise.all([page.waitForLoadState('networkidle'), page.locator('[data-board-search-all]').click()]);
if (!page.url().includes('/workboard/search')) fail('전체 검색 화면으로 가지 않았다', page.url());
const total1 = Number(await page.locator('[data-search-total]').innerText());
if (total1 !== 9) fail('전체 기간 결과가 적다', String(total1));
await page.screenshot({ path: path.join(shotDir, 'search-results-1280.png'), fullPage: true });

// 쪽 이동 → 2쪽
await page.goto(`${base}/workboard/search?q=${encodeURIComponent('페이지업무')}`, { waitUntil: 'networkidle' });
const rows1 = await page.locator('[data-search-row]').count();
if (rows1 !== 50) fail('1쪽 50건이 아니다', String(rows1));
await Promise.all([page.waitForLoadState('networkidle'), page.locator('[data-search-pager] a:has-text("다음")').click()]);
if (!page.url().includes('page=2')) fail('2쪽으로 가지 않았다', page.url());
const rows2 = await page.locator('[data-search-row]').count();
if (rows2 !== 1) fail('2쪽 1건이 아니다', String(rows2));
// 결과 클릭 → 업무 상세 → 뒤로 → 검색어·쪽 유지
const urlBefore = page.url();
await Promise.all([page.waitForLoadState('networkidle'), page.locator('[data-search-open]').first().click()]);
if (!page.url().includes('/workboard/tasks/')) fail('업무 상세로 가지 않았다', page.url());
await page.goBack({ waitUntil: 'networkidle' });
if (page.url() !== urlBefore) fail('뒤로 가기 후 URL 이 달라졌다', page.url());
if ((await page.locator('[data-search-q]').inputValue()) !== '페이지업무') fail('뒤로 가기 후 검색어가 사라졌다');
if ((await page.locator('[data-search-row]').count()) !== 1) fail('뒤로 가기 후 쪽이 유지되지 않았다');
if (page.errs.length) fail('JS 오류', page.errs.join('\n'));

// ---- 모바일 390 ----
page = await newPage(390, 800);
await page.goto(`${base}/workboard/board?view=month&date=2026-10-19&auto=0`, { waitUntil: 'networkidle' });
const form = page.locator('[data-board-search-form]');
if (await form.isVisible()) fail('모바일에서 검색창이 접혀 있지 않다');
const toggle = page.locator('[data-board-search-toggle]');
if (!(await toggle.isVisible())) fail('모바일 검색 아이콘이 없다');
await page.screenshot({ path: path.join(shotDir, 'board-search-mobile-closed-390.png') });
await toggle.click();
if (!(await form.isVisible())) fail('모바일에서 아이콘을 눌러도 펼쳐지지 않는다');
await page.locator('[data-board-search-input]').fill('페이지업무0');
await Promise.all([page.waitForLoadState('networkidle'), page.locator('[data-board-search-input]').press('Enter')]);
if (!(await page.locator('[data-board-search-form]').isVisible())) fail('검색어가 있으면 펼쳐진 채여야 한다');
await page.screenshot({ path: path.join(shotDir, 'board-search-mobile-open-390.png') });
const overflowBoard = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
await page.goto(`${base}/workboard/search?q=${encodeURIComponent('페이지업무')}`, { waitUntil: 'networkidle' });
const overflowSearch = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
await page.screenshot({ path: path.join(shotDir, 'search-results-mobile-390.png'), fullPage: true });
if (overflowSearch > 1) fail('모바일 검색 결과에 가로 스크롤이 있다', String(overflowSearch));
if (overflowBoard > 1) fail('모바일 보드에 가로 스크롤이 생겼다', String(overflowBoard));
if (page.errs.length) fail('JS 오류', page.errs.join('\n'));
await browser.close();
console.log('ok');
