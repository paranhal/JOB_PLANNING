import { createRequire } from 'node:module';
import path from 'node:path';

const require = createRequire(import.meta.url);
const base = process.env.BASE_URL;
const cookie = process.env.ADMIN_COOKIE;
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
const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
const u = new URL(base);
await context.addCookies([
  { name: 'token', value: cookie, url: base },
  { name: 'token', value: cookie, domain: u.hostname, path: '/' },
]);
const page = await context.newPage();
page.on('dialog', (d) => d.accept());
const errs = [];
page.on('pageerror', (e) => errs.push(String(e)));

// 1) 등록 폼: 사이트 두 곳을 골라 저장
await page.goto(base + '/sales/new', { waitUntil: 'networkidle' });
await page.fill('textarea[name=name]', '브라우저 다중 사이트 사업');
const picker = page.locator('[data-sales-site-picker]');
if (!(await picker.isVisible())) fail('대상 사이트 입력란이 보이지 않는다');
// 95-258: 고객 구분(학교)으로 찾아 이 쪽 전체 선택
await picker.locator('[data-site-bulk-industry] [data-industry="학교"]').click();
await picker.locator('[data-site-bulk-row]').first().waitFor({ timeout: 8000 });
await picker.locator('[data-site-bulk-page-all]').click();
const csv = await picker.locator('[data-site-bulk-field]').inputValue();
if (csv.split(',').filter(Boolean).length !== 2) fail('선택한 사이트 쉼표 필드가 2개가 아니다', csv);
await page.screenshot({ path: path.join(shotDir, 'sales-sites-form-1280.png'), fullPage: true });
await Promise.all([page.waitForURL(/\/sales\/SP-/, { timeout: 15000 }), page.click('button[type=submit]:has-text("저장")')]);

// 2) 상세: 0/2
await page.waitForSelector('[data-sales-sites]');
let prog = (await page.locator('[data-sales-sites] [data-site-progress]').innerText()).trim();
if (prog !== '0/2') fail('초기 진행이 0/2 가 아니다', prog);
const noOverflow = await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 8);
if (!noOverflow) fail('가로 넘침');

// 3) 방문 활동을 사이트에 붙이면 1/2
await page.keyboard.press('Escape'); // 등록 직후 안내 창 닫기
await page.click('text=+ 활동 추가 >> nth=0');
const form = page.locator('form[x-ref=actForm]');
await form.locator('[name=activity_type]').selectOption('other');
await form.locator('[name=activity_method]').selectOption('visit');
const siteSel = form.locator('[name=site_customer_id]');
if (!(await siteSel.count())) fail('활동 폼에 방문 사이트 칸이 없다');
await siteSel.selectOption({ index: 1 });
await form.locator('[name=title]').fill('가나 현장 방문');
const saved = page.waitForResponse((r) => r.url().includes('/activities') && r.request().method() === 'POST', { timeout: 15000 });
await form.locator('button[type=submit]').first().click();
const resp = await saved;
if (resp.status() >= 400) fail('활동 저장 실패', resp.status());
await page.waitForTimeout(800); // 저장 뒤 화면이 스스로 다시 불러온다
await page.goto(page.url().split('?')[0], { waitUntil: 'networkidle' });
prog = (await page.locator('[data-sales-sites] [data-site-progress]').innerText()).trim();
if (prog !== '1/2') fail('방문 후 진행이 1/2 가 아니다', prog);
await page.screenshot({ path: path.join(shotDir, 'sales-sites-detail-1280.png'), fullPage: true });
await page.locator('[data-sales-sites]').screenshot({ path: path.join(shotDir, 'sales-sites-card-1280.png') });

// 3-2) 휴면 대화상자가 열리고 닫힌다(x-data 범위 안에 있어야 한다)
await page.click('button:has-text("휴면") >> nth=0');
const sleepDlg = page.locator('form[action$="/sleep"]');
await sleepDlg.waitFor({ state: 'visible', timeout: 5000 });
await sleepDlg.locator('button:has-text("취소")').click();
await sleepDlg.waitFor({ state: 'hidden', timeout: 5000 });

// 4) 390px 모바일 가로 넘침 없음
await page.setViewportSize({ width: 390, height: 844 });
await page.reload({ waitUntil: 'networkidle' });
if (!(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 8))) fail('390px 가로 넘침');
await page.screenshot({ path: path.join(shotDir, 'sales-sites-detail-390.png'), fullPage: true });

if (errs.length) fail('페이지 오류', errs.join('\n'));
await browser.close();
console.log('ok');
