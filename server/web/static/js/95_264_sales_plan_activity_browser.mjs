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
await context.addCookies([
  { name: 'token', value: cookie, url: base },
  { name: 'token', value: cookie, domain: u.hostname, path: '/' },
]);
const page = await context.newPage();
page.on('dialog', (d) => d.accept());
const errs = [];
page.on('pageerror', (e) => errs.push(String(e)));

async function planState() {
  await page.goto(`${base}/sales/${salesID}?tab=plan`, { waitUntil: 'networkidle' });
  const row = page.locator(`[data-plan-package="${pkgID}"]`);
  return {
    state: await row.getAttribute('data-pkg-state'),
    pct: (await row.locator('[data-pkg-pct]').innerText()).trim(),
    late: await row.locator('[data-pkg-late-badge]').count(),
  };
}

// 1) 처음: 대기 0%, 기한이 지나 지연
let st = await planState();
if (st.state !== 'wait' || st.pct !== '0%' || st.late !== 1) fail('초기 상태', JSON.stringify(st));
await page.locator('[data-sales-plan]').screenshot({ path: path.join(shotDir, 'plan-before-activity-1280.png') });

// 2) 활동 등록 폼에서 하부 업무 선택 후 저장
await page.goto(`${base}/sales/${salesID}`, { waitUntil: 'networkidle' });
await page.click('text=+ 활동 추가 >> nth=0');
const form = page.locator('form[x-ref=actForm]');
await form.locator('[name=activity_type]').selectOption('other');
await form.locator('[name=activity_method]').selectOption('call');
await form.locator('[name=activity_date]').fill('2020-01-02');
await form.locator('[name=title]').fill('견적서 발송 통화');
const sel = form.locator('[name=package_id]');
if (!(await sel.count())) fail('활동 폼에 하부 업무 선택이 없다');
const optLabels = await sel.locator('option').allInnerTexts();
if (!optLabels.some((t) => t.includes('제안 › 견적 제출'))) fail('「단계 › 하부 업무」 형식이 아니다', optLabels.join('|'));
await sel.selectOption(pkgID);
const saved = page.waitForResponse((r) => r.url().includes('/activities') && r.request().method() === 'POST', { timeout: 15000 });
await form.locator('button[type=submit]').first().click();
const resp = await saved;
if (resp.status() >= 400) fail('활동 저장 실패', resp.status());
await page.waitForTimeout(800);

// 3) 진행 바 변화: 대기 0% → 진행 50%, 요약 50%
st = await planState();
if (st.state !== 'run' || st.pct !== '50%') fail('활동 연결 후 상태', JSON.stringify(st));
const sum = (await page.locator('[data-plan-summary]').innerText()).replace(/\s+/g, ' ');
if (!sum.includes('수행 진행 50%')) fail('요약', sum);
if (st.late !== 1) fail('진행이어도 기한이 지났으면 지연이어야 한다', JSON.stringify(st));
await page.locator('[data-pkg-acts] summary').first().click();
await page.locator('[data-sales-plan]').screenshot({ path: path.join(shotDir, 'plan-after-activity-1280.png') });

// 4) 활동 카드의 「수행: 단계 › 하부 업무」 칩, 수정 폼에 연결이 채워짐
await page.goto(`${base}/sales/${salesID}?tab=timeline`, { waitUntil: 'networkidle' });
const chip = page.locator('[data-activity-package-chip]').first();
if (!(await chip.isVisible()) || !(await chip.innerText()).includes('수행: 제안 › 견적 제출')) fail('활동 카드 칩이 없다');
await page.locator('button[data-id]:has-text("수정")').first().click();
await page.waitForTimeout(300);
const cur = await page.locator('form[x-ref=actForm] [name=package_id]').inputValue();
if (cur !== pkgID) fail('수정 폼에 연결 값이 채워지지 않았다', cur);
await page.screenshot({ path: path.join(shotDir, 'activity-chip-1280.png') });

// 5) 영업 대시보드 「수행 지연」 카드
await page.goto(`${base}/sales/dashboard`, { waitUntil: 'networkidle' });
const card = page.locator('[data-plan-overdue]');
if (!(await card.isVisible())) fail('수행 지연 카드가 없다');
const ct = (await card.innerText()).replace(/\s+/g, ' ');
if (!ct.includes('견적 제출') || !ct.includes('D+')) fail('카드 내용', ct);
await card.screenshot({ path: path.join(shotDir, 'dashboard-overdue-1280.png') });

// 6) 400px 가로 스크롤 없음(수행 구조·대시보드)
await page.setViewportSize({ width: 400, height: 800 });
for (const url of [`${base}/sales/${salesID}?tab=plan`, `${base}/sales/dashboard`]) {
  await page.goto(url, { waitUntil: 'networkidle' });
  if (!(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1))) fail('400px 가로 스크롤', url);
}
await page.locator('[data-plan-overdue]').screenshot({ path: path.join(shotDir, 'dashboard-overdue-400.png') });
if (errs.length) fail('JS 오류', errs.join('\n'));
await browser.close();
console.log('ok');
