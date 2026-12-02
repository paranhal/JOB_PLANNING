// 95-258(확대): 업무 등록(작업 수행·사이트 구성) 일괄 선택 — 사업 범위 목록, 구분 필터, 전체 선택, 저장. 1280/390.
import { createRequire } from 'node:module';
import fs from 'node:fs';
import path from 'node:path';
const require = createRequire(import.meta.url);
const base = process.env.BASE_URL, cookie = process.env.AUTH_COOKIE;
const shotDir = process.env.SCREENSHOT_DIR || '.';
if (!base || !cookie) { console.error('env'); process.exit(1); }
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

for (const [label, vp] of [['1280', { width: 1280, height: 900 }], ['390', { width: 390, height: 844 }]]) {
  const context = await browser.newContext({ viewport: vp });
  const u = new URL(base);
  await context.addCookies([{ name: 'token', value: cookie, url: base }, { name: 'token', value: cookie, domain: u.hostname, path: '/' }]);
  const page = await context.newPage();
  page.on('pageerror', (e) => errors.push(e.message));
  await page.goto(base + '/workboard?new=1&kind=project_work', { waitUntil: 'networkidle' });
  const form = page.locator('#new-work-form-slot form').first();
  await form.waitFor({ timeout: 15000 });
  await form.locator('input[name="title"]').fill('브라우저 일괄 ' + label);
  await form.locator('input[name="work_subtype"][value="build"]').check();
  // 사업 선택(피커 상태에 직접)
  await page.waitForSelector('#new-work-form-slot [data-project-picker] input[type="search"]', { state: 'visible' });
  const picked = await page.evaluate(() => {
    const root = document.querySelector('#new-work-form-slot [data-project-picker]');
    const d = window.Alpine && Alpine.$data(root);
    if (!d || !d.pick) return false;
    d.pick('WPB', '대량 사이트 사업', '');
    return true;
  });
  ok(picked, label + ' 사업 선택');
  await page.waitForTimeout(500);
  await form.locator('[data-compose-radio="sites"]').check();
  await page.waitForTimeout(500);
  const bulk = form.locator('[data-site-bulk-task]');
  await bulk.waitFor({ state: 'visible', timeout: 8000 });
  // 사업이 정해져 있으면 조건 없이도 이 사업의 사이트 목록이 나온다
  await bulk.locator('[data-site-bulk-row]').first().waitFor({ timeout: 8000 });
  const total = async () => parseInt((await bulk.locator('[data-site-bulk-total]').innerText()).replace(/,/g, ''), 10);
  const count = async () => (await bulk.locator('[data-site-bulk-count]').count()) ? parseInt((await bulk.locator('[data-site-bulk-count]').innerText()).replace(/,/g, ''), 10) : 0;
  ok((await total()) === 320, label + ' 사업 사이트 320곳', await total());
  // 구분 필터: 도서관(10곳 중 1곳 → 32곳)
  await bulk.locator('[data-site-bulk-industry] [data-industry="도서관"]').click();
  await page.waitForTimeout(700);
  ok((await total()) === 32, label + ' 도서관 32곳', await total());
  await bulk.locator('[data-site-bulk-all]').click();
  await page.waitForFunction(() => { const el = document.querySelector('[data-site-bulk-count]'); return el && el.innerText.trim() === '32'; }, null, { timeout: 8000 }).catch(() => fail(label + ' 도서관 전체 선택', count()));
  // 필터를 학교로 바꿔도 선택 유지, 학교 전체를 더하면 320
  await bulk.locator('[data-site-bulk-industry] [data-industry="학교"]').click();
  await page.waitForTimeout(700);
  ok((await count()) === 32, label + ' 필터 변경 뒤 선택 유지', await count());
  await bulk.locator('[data-site-bulk-all]').click();
  await page.waitForFunction(() => { const el = document.querySelector('[data-site-bulk-count]'); return el && el.innerText.trim() === '320'; }, null, { timeout: 8000 }).catch(() => fail(label + ' 320곳', count()));
  ok((await bulk.locator('[data-site-bulk-field]').inputValue()).split(',').length === 320, label + ' 쉼표 필드 320개');
  // 칩 320개를 그리지 않는다(요약만)
  ok((await bulk.locator('[data-site-bulk-selected-list] li').count()) === 0, label + ' 접힌 상태에서 목록을 그리지 않는다');
  ok(await noOverflow(page), label + ' 가로 넘침');
  await bulk.scrollIntoViewIfNeeded();
  if (label === '1280') {
    // 시간·담당 기본값으로 저장
    await page.screenshot({ path: path.join(shotDir, 'task-bulk-' + label + '.png') });
    await Promise.all([page.waitForURL((url) => url.href.includes('ok=task') || url.href.includes('err='), { timeout: 30000 }), form.locator('button[type="submit"]').last().click()]);
    ok(page.url().includes('ok=task'), label + ' 저장 결과 ' + page.url());
  } else {
    // 좁은 화면은 폼 전체를 펼쳐 캡처한다(저장은 1280 에서 확인).
    await page.evaluate(() => { document.querySelectorAll('[data-new-work-dialog] .overflow-y-auto, [data-new-work-dialog] .overflow-hidden').forEach((e) => { e.style.overflow = 'visible'; e.style.maxHeight = 'none'; }); });
    await page.locator('#new-work-form-slot').screenshot({ path: path.join(shotDir, 'task-bulk-' + label + '.png') });
  }
  await context.close();
}
await browser.close();
if (errors.length) fail('페이지 오류');
console.log('OK');
