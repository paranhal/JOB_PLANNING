// 95-258: 사이트 일괄 선택기 — 구분·시도·시군구 필터, 이 쪽/조회 결과 전체 선택, 선택 유지, 요약, 저장. 1280/390.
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
  page.on('dialog', (d) => d.accept());
  await page.goto(base + '/sales/new', { waitUntil: 'networkidle' });
  await page.fill('textarea[name=name]', '일괄 선택 ' + label);
  const pk = page.locator('[data-sales-site-picker]');
  await pk.waitFor({ state: 'visible' });
  const total = () => pk.locator('[data-site-bulk-total]').innerText().then((t) => parseInt(t.replace(/,/g, ''), 10));
  const count = async () => (await pk.locator('[data-site-bulk-count]').count()) ? parseInt((await pk.locator('[data-site-bulk-count]').innerText()).replace(/,/g, ''), 10) : 0;

  // 처음에는 안내만, 검색어 1글자는 목록이 없다
  ok(await pk.locator('[data-site-bulk-hint]').isVisible(), label + ' 초기 안내');
  await pk.locator('[data-site-bulk-q]').fill('대');
  await page.waitForTimeout(500);
  ok(!(await pk.locator('[data-site-bulk-row]').count()), label + ' 1글자 검색은 목록 없음');
  await pk.locator('[data-site-bulk-q]').fill('');

  // 구분 학교 → 목록(검색어 없이) · 총 건수
  await pk.locator('[data-site-bulk-industry] [data-industry="학교"]').click();
  await pk.locator('[data-site-bulk-row]').first().waitFor({ timeout: 8000 });
  ok((await total()) === 260, label + ' 학교 총 건수', await total());
  ok((await pk.locator('[data-site-bulk-row]').count()) === 50, label + ' 한 쪽 50곳');
  ok(await pk.locator('[data-site-bulk-pager]').isVisible(), label + ' 쪽 이동 표시');
  // 시도 → 시군구
  await pk.locator('[data-site-bulk-sido]').selectOption('충청남도');
  await page.waitForTimeout(500);
  await pk.locator('[data-site-bulk-sigungu]').selectOption('홍성군');
  await page.waitForTimeout(500);
  ok((await total()) === 260, label + ' 시군구 필터 후 건수');

  // 이 쪽 전체 선택 → 50, 다음 쪽 이동해도 선택 유지, 또 이 쪽 전체 → 100
  await pk.locator('[data-site-bulk-page-all]').click();
  ok((await count()) === 50, label + ' 이 쪽 전체 선택', await count());
  await pk.locator('[data-site-bulk-pager] button:has-text("다음")').click();
  await page.waitForTimeout(500);
  await pk.locator('[data-site-bulk-page-all]').click();
  ok((await count()) === 100, label + ' 다음 쪽 선택 후 누적', await count());
  // 한 곳 해제(×) 는 요약 목록에서
  await pk.locator('[data-site-bulk-toggle]').click();
  await pk.locator('[data-site-bulk-selected-list] li button').first().click();
  ok((await count()) === 99, label + ' 개별 해제');

  // 다른 구분(도서관)으로 바꿔도 선택이 유지되고, 조회 결과 전체 선택으로 40곳이 더해진다
  await pk.locator('[data-site-bulk-industry] [data-industry="도서관"]').click();
  await page.waitForTimeout(600);
  ok((await count()) === 99, label + ' 필터 변경 뒤 선택 유지', await count());
  await pk.locator('[data-site-bulk-all]').click();
  await page.waitForFunction(() => { const el = document.querySelector('[data-site-bulk-count]'); return el && el.innerText.trim() === '139'; }, null, { timeout: 8000 }).catch(() => fail(label + ' 조회 결과 전체 선택 누적', count()));
  // 같은 결과를 다시 전체 선택해도 중복되지 않는다
  await pk.locator('[data-site-bulk-all]').click();
  await page.waitForTimeout(800);
  ok((await count()) === 139, label + ' 중복 선택 방지', await count());
  // 학교 전체(260) 추가 → 300, 요약 미리보기와 접힘
  await pk.locator('[data-site-bulk-industry] [data-industry="학교"]').click();
  await page.waitForTimeout(500);
  await pk.locator('[data-site-bulk-all]').click();
  await page.waitForFunction(() => { const el = document.querySelector('[data-site-bulk-count]'); return el && el.innerText.trim() === '300'; }, null, { timeout: 8000 }).catch(() => fail(label + ' 300곳', count()));
  await pk.locator('[data-site-bulk-toggle]').click(); // 접기
  ok(await noOverflow(page), label + ' 가로 넘침');
  await pk.scrollIntoViewIfNeeded();
  await page.screenshot({ path: path.join(shotDir, 'bulk-picker-' + label + '.png'), fullPage: true });

  // 저장 → 상세에 300곳(0/300), 한 쪽(50)만 그린다
  const csv = await pk.locator('[data-site-bulk-field]').inputValue();
  ok(csv.split(',').length === 300, label + ' 쉼표 필드 300개', csv.split(',').length);
  await Promise.all([page.waitForURL(/\/sales\/SP-/, { timeout: 20000 }), page.click('button[type=submit]:has-text("저장")')]);
  await page.waitForSelector('[data-sales-sites]');
  await page.keyboard.press('Escape');
  ok((await page.locator('[data-sales-sites] [data-site-progress]').innerText()).trim() === '0/300', label + ' 상세 진행 0/300');
  ok((await page.locator('[data-site-row]').count()) === 50, label + ' 상세는 한 쪽만');
  ok(await page.locator('[data-sites-pager]').isVisible(), label + ' 상세 쪽 이동');
  ok(await noOverflow(page), label + ' 상세 가로 넘침');
  await page.locator('[data-sales-sites]').screenshot({ path: path.join(shotDir, 'sales-sites-card-' + label + '.png') });

  // 상세 「사이트 추가」: 이미 등록된 사이트는 등록됨 표시·선택 불가
  const add = page.locator('[data-sites-add-form]');
  await add.locator('[data-site-bulk-industry] [data-industry="도서관"]').click();
  await add.locator('[data-site-bulk-row]').first().waitFor({ timeout: 8000 });
  ok((await add.locator('[data-site-bulk-row]:disabled').count()) === 40, label + ' 이미 등록한 도서관 40곳은 선택 불가');
  await add.locator('[data-site-bulk-industry] [data-industry="공공기관"]').click();
  await add.locator('[data-site-bulk-row]:not(:disabled)').first().waitFor({ timeout: 8000 });
  await add.locator('[data-site-bulk-all]').click();
  await page.waitForTimeout(800);
  await add.locator('[data-sites-add-submit]').click();
  await page.waitForSelector('[data-site-added]', { timeout: 15000 });
  ok((await page.locator('[data-site-added]').innerText()).includes('30곳을 추가했습니다'), label + ' 추가 결과 안내', await page.locator('[data-site-added]').innerText());
  await add.locator('[data-site-bulk-industry] [data-industry="학교"]').click();
  await add.locator('[data-site-bulk-row]').first().waitFor({ timeout: 8000 });
  ok((await add.locator('[data-site-bulk-row]:disabled').count()) === 50, label + ' 등록된 사이트는 선택 불가');
  ok(await page.locator('[data-site-progress]').first().innerText().then((t) => t.trim() === '0/330'), label + ' 330곳');
  await context.close();
}
await browser.close();
if (errors.length) fail('페이지 오류');
console.log('OK');
