import { createRequire } from 'node:module';
import path from 'node:path';

const require = createRequire(import.meta.url);
const base = process.env.BASE_URL;
const cookie = process.env.ADMIN_COOKIE;
const salesID = process.env.SALES_ID;
const pkgID = process.env.PKG_ID;
const shotDir = process.env.SCREENSHOT_DIR || '.';
if (!base || !cookie || !salesID || !pkgID) { console.error('env'); process.exit(1); }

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
page.on('dialog', (d) => d.accept());
const errs = [];
page.on('pageerror', (e) => errs.push(String(e)));

const planUrl = `${base}/sales/${salesID}?tab=plan`;
await page.goto(planUrl, { waitUntil: 'networkidle' });

// 1) 작업 계획 추가: 이름 검색 → 검색 결과 모두 선택(600곳 중 "시연학교12" 계열) → 저장
await page.locator('[data-add-plan-toggle]').first().click();
const form = page.locator('[data-plan-create]').first();
await form.locator('[name=name]').fill('1차 방문');
await form.locator('[name=due_date]').fill('2020-01-01');
await form.locator('input[type=search]').fill('시연학교12');
await form.locator('button:has-text("검색 결과 모두 선택")').click();
const cnt = (await form.locator('[data-plan-site-count]').innerText()).replace(/\s+/g, ' ');
if (!/선택 \d+곳 \/ 등록 600곳/.test(cnt)) fail('선택 개수 표시', cnt);
const picked = parseInt(cnt.match(/선택 (\d+)곳/)[1], 10);
if (picked < 11) fail('검색 결과 선택이 적다', picked);
await page.locator('[data-plan-create] button[type=submit]').first().click();
await page.waitForLoadState('networkidle');
const row = page.locator('[data-plan-row]').first();
if (!(await row.isVisible())) fail('계획 행이 없다');
const countTxt = (await row.locator('[data-plan-count]').innerText()).trim();
if (countTxt !== `방문 0/${picked}곳`) fail('계획 방문 수', countTxt);
if ((await page.locator('[data-plan-row] .badge-danger').count()) < 1) fail('기한 지난 계획에 지연 배지가 없다');
await page.screenshot({ path: path.join(shotDir, 'plan-sites-created-1280.png') }).catch(() => {});
await page.locator('[data-pkg-plans]').first().screenshot({ path: path.join(shotDir, 'plan-sites-created-1280.png') });

// 2) 미방문 사이트 방문 등록 → 활동 폼이 방문·하부 업무·사이트가 채워져 열린다
await row.locator('[data-plan-unvisited-toggle]').click();
const firstReg = row.locator('[data-visit-reg]').first();
const siteId = await firstReg.getAttribute('data-visit-reg');
await firstReg.click();
const af = page.locator('form[x-ref=actForm]');
await af.waitFor({ state: 'visible', timeout: 5000 });
if ((await af.locator('[name=activity_method]').inputValue()) !== 'visit') fail('방법이 방문이 아니다');
if ((await af.locator('[name=package_id]').inputValue()) !== pkgID) fail('하부 업무 미선택');
if ((await af.locator('[name=site_customer_id]').inputValue()) !== siteId) fail('사이트 미선택');
await af.locator('[name=activity_type]').selectOption('other');
await af.locator('[name=activity_date]').fill('2020-01-02');
await af.locator('[name=title]').fill('방문 등록 테스트');
const saved = page.waitForResponse((r) => r.url().includes('/activities') && r.request().method() === 'POST', { timeout: 15000 });
await af.locator('button[type=submit]').first().click();
const resp = await saved;
if (resp.status() >= 400) fail('저장 실패', resp.status());
await page.waitForTimeout(800);
await page.goto(planUrl, { waitUntil: 'networkidle' });
const after = (await page.locator('[data-plan-row] [data-plan-count]').first().innerText()).trim();
if (after !== `방문 1/${picked}곳`) fail('방문 등록 후 집계', after);
const chip = page.locator(`[data-plan-site="${siteId}"]`).first();
if ((await chip.getAttribute('data-visited')) === null) fail('칩이 방문함으로 안 바뀐다');
await page.locator('[data-pkg-plans]').first().screenshot({ path: path.join(shotDir, 'plan-sites-visited-1280.png') });

// 3) 400px 가로 스크롤 없음
await page.setViewportSize({ width: 400, height: 800 });
await page.goto(planUrl, { waitUntil: 'networkidle' });
if (!(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1))) fail('400px 가로 스크롤');
await page.locator('[data-pkg-plans]').first().screenshot({ path: path.join(shotDir, 'plan-sites-400.png') });
if (errs.length) fail('JS 오류', errs.join('\n'));
await browser.close();
console.log('ok');
