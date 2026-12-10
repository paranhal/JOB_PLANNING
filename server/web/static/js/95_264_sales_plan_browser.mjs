import { createRequire } from 'node:module';
import path from 'node:path';

const require = createRequire(import.meta.url);
const base = process.env.BASE_URL;
const cookie = process.env.ADMIN_COOKIE;
const salesID = process.env.SALES_ID;
const shotDir = process.env.SCREENSHOT_DIR || '.';
if (!base || !cookie || !salesID) { console.error('env'); process.exit(1); }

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
async function open(width, height) {
  const context = await browser.newContext({ viewport: { width, height } });
  await context.addCookies([
    { name: 'token', value: cookie, url: base },
    { name: 'token', value: cookie, domain: u.hostname, path: '/' },
  ]);
  const page = await context.newPage();
  page.on('dialog', (d) => d.accept());
  const errs = [];
  page.on('pageerror', (e) => errs.push(String(e)));
  return { context, page, errs };
}

// 1) 1280px: 단계 추가 → 하부 업무 추가 → 직접 완료 → 새로고침 후 유지
{
  const { context, page, errs } = await open(1280, 900);
  await page.goto(`${base}/sales/${salesID}?tab=plan`, { waitUntil: 'networkidle' });
  if (!(await page.locator('[data-plan-empty]').isVisible())) fail('빈 상태 안내가 안 보인다');
  await page.fill('[data-phase-create] input[name=name]', '현황 파악');
  await Promise.all([page.waitForURL(/tab=plan/), page.click('[data-phase-add]')]);
  await page.waitForSelector('[data-plan-phase]');
  await page.click('[data-add-package-toggle]');
  await page.fill('[data-pkg-create] input[name=name]', '담당자 면담');
  await page.fill('[data-pkg-create] input[name=due_date]', '2020-01-01');
  await Promise.all([page.waitForURL(/tab=plan/), page.click('[data-pkg-create] button[type=submit]')]);
  await page.waitForSelector('[data-plan-package]');
  if (!(await page.locator('[data-pkg-late-badge]').isVisible())) fail('기한이 지난 하부 업무에 지연 배지가 없다');
  const lateTxt = (await page.locator('[data-plan-late-count]').innerText()).trim();
  if (lateTxt !== '지연 1건') fail('요약 지연 건수', lateTxt);
  await page.locator('[data-sales-plan]').screenshot({ path: path.join(shotDir, 'plan-late-1280.png') });
  await Promise.all([page.waitForURL(/tab=plan/), page.click('[data-pkg-done]')]);
  await page.waitForSelector('[data-pkg-state=done]');
  let pct = (await page.locator('[data-pkg-pct]').first().innerText()).trim();
  if (pct !== '100%') fail('완료 후 진행률', pct);
  await page.reload({ waitUntil: 'networkidle' });
  if (!(await page.locator('[data-pkg-state=done]').count())) fail('새로고침 후 완료가 유지되지 않는다');
  if (await page.locator('[data-pkg-late-badge]').count()) fail('완료 후에도 지연이 남는다');
  const sum = (await page.locator('[data-plan-summary]').innerText()).replace(/\s+/g, ' ');
  if (!sum.includes('수행 진행 100%') || !sum.includes('단계 1/1') || !sum.includes('지연 0건')) fail('요약', sum);
  await page.locator('[data-sales-plan]').screenshot({ path: path.join(shotDir, 'plan-done-1280.png') });
  // 완료 취소
  await Promise.all([page.waitForURL(/tab=plan/), page.click('[data-pkg-done]')]);
  if (await page.locator('[data-pkg-state=done]').count()) fail('완료 취소가 안 된다');
  if (errs.length) fail('JS 오류', errs.join('\n'));
  await context.close();
}

// 2) 400px: 가로 스크롤 없음
{
  const { context, page, errs } = await open(400, 800);
  await page.goto(`${base}/sales/${salesID}?tab=plan`, { waitUntil: 'networkidle' });
  await page.waitForSelector('[data-plan-package]');
  const ok = await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1);
  if (!ok) fail('400px 에서 가로 스크롤이 생긴다', await page.evaluate(() => document.documentElement.scrollWidth));
  await page.locator('[data-sales-plan]').scrollIntoViewIfNeeded();
  await page.locator('[data-sales-plan]').screenshot({ path: path.join(shotDir, 'plan-400.png') });
  if (errs.length) fail('JS 오류', errs.join('\n'));
  await context.close();
}
await browser.close();
console.log('ok');
