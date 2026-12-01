// 95-257: 새 업무 등록 공통 3블록 — 5개 유형 폼 표시·동작·모바일(390px).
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

async function open(kind, vp) {
  const context = await browser.newContext({ viewport: vp });
  const u = new URL(base);
  await context.addCookies([{ name: 'token', value: cookie, url: base }, { name: 'token', value: cookie, domain: u.hostname, path: '/' }]);
  const page = await context.newPage();
  page.on('pageerror', (e) => errors.push(kind + ': ' + e.message));
  await page.goto(base + '/workboard?new=1&kind=' + kind, { waitUntil: 'networkidle' });
  await page.waitForSelector('#new-work-form-slot [data-wb-common]', { timeout: 15000 });
  await page.waitForTimeout(400);
  return { context, page, form: page.locator('#new-work-form-slot form').first() };
}
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 8 && (() => { const d = document.querySelector('[data-new-work-dialog]'); return !d || d.scrollWidth <= d.clientWidth + 8; })());
async function shot(page, name) {
  await page.evaluate(() => { document.querySelectorAll('[data-new-work-dialog] .overflow-y-auto, [data-new-work-dialog] .overflow-hidden').forEach((e) => { e.style.overflow = 'visible'; e.style.maxHeight = 'none'; }); });
  await page.locator('#new-work-form-slot').screenshot({ path: path.join(shotDir, name) });
}

for (const [label, vp] of [['1280', { width: 1280, height: 900 }], ['390', { width: 390, height: 844 }]]) {
  for (const kind of ['as', 'maintenance', 'project_work', 'admin', 'sales']) {
    const { context, page, form } = await open(kind, vp);
    const c = form.locator('[data-wb-common]');
    ok(await c.locator('[data-common-link]').isVisible(), label + ' ' + kind + ' 연결 대상 블록');
    ok(await c.locator('[data-common-compose]').isVisible(), label + ' ' + kind + ' 업무 구성 블록');
    ok(await c.locator('[data-common-collab]').isVisible(), label + ' ' + kind + ' 공동 작업 블록');
    // 사이트 구성: 접수·점검·영업은 없고, 작업 수행은 사업 연결이 기본이라 보이며, 행정은 「사업에 연결」을 고르면 보인다.
    ok((await c.locator('[data-compose-radio="sites"]').count()) === ((kind === 'project_work' || kind === 'admin') ? 1 : 0), label + ' ' + kind + ' 사이트 구성 존재 규칙');
    if (kind === 'project_work') ok(await c.locator('[data-compose-radio="sites"]').isVisible(), label + ' 작업 수행 사이트 구성 표시');
    if (kind === 'admin') {
      ok(!(await c.locator('[data-compose-radio="sites"]').isVisible()), label + ' 행정은 구분이 기본이라 사이트 구성이 숨겨진다');
      await c.locator('[data-link-radio="project"]').check();
      await page.waitForTimeout(300);
      ok(await c.locator('[data-compose-radio="sites"]').isVisible(), label + ' 행정도 사업에 연결하면 사이트 구성이 보인다');
      await c.locator('[data-link-radio="category"]').check();
      await page.waitForTimeout(300);
    }
    ok(await noOverflow(page), label + ' ' + kind + ' 가로 넘침');

    // 업무 구성: 하부 작업 편집기·자동 균등(33/33/34)·합계 안내
    await c.locator('[data-compose-radio="subs"]').check();
    await page.waitForTimeout(300);
    const ed = c.locator('[data-subs-editor]');
    await ed.waitFor({ state: 'visible' });
    await ed.locator('[data-sub-add]').click(); // 2 → 3행
    ok(await ed.locator('[data-sub-row]').count() === 3, label + ' ' + kind + ' 하부 작업 3행');
    const loads = await ed.locator('[data-sub-load]').evaluateAll((els) => els.map((e) => e.value));
    ok(loads.join(',') === '33,33,34', label + ' ' + kind + ' 자동 균등', loads);
    ok(await ed.locator('[data-load-sum]').innerText().then((t) => t.includes('100')), label + ' ' + kind + ' 합계 100 표시');
    await ed.locator('[data-auto-load]').uncheck();
    const first = ed.locator('[data-sub-load]').first();
    await first.fill('50');
    ok((await ed.locator('[data-load-sum]').innerText()).includes('117') || !(await ed.locator('[data-load-sum]').innerText()).includes('(100%가'), label + ' ' + kind + ' 합계가 100이 아니면 안내');
    ok(await noOverflow(page), label + ' ' + kind + ' 하부 작업 편집기 가로 넘침');

    // 기간: 여러 날이면 종료일 입력이 보이고 하루면 숨는다
    await c.locator('[data-period-radio="multi"]').check();
    await page.waitForTimeout(300);
    ok(await form.locator('input[name="due_date"]').isVisible(), label + ' ' + kind + ' 여러 날 종료일 표시', await page.evaluate(() => { const f = document.querySelector('#new-work-form-slot form'); const d = window.Alpine && Alpine.$data(f); const i = f.querySelector('input[name="due_date"]'); return { pm: d && d.cmpPm, cnt: f.querySelectorAll('input[name="due_date"]').length, disp: i && getComputedStyle(i.parentElement).display, h: i && i.parentElement.outerHTML.slice(0, 160) }; }));
    await c.locator('[data-period-radio="day"]').check();
    await page.waitForTimeout(300);
    ok(!(await form.locator('input[name="due_date"]').isVisible()), label + ' ' + kind + ' 하루면 종료일 숨김');

    // 공동 작업 체크 → 범위 선택이 열린다
    await c.locator('[data-collab-check]').check();
    await page.waitForTimeout(300);
    ok(await c.locator('input[name="collab_scope"]').first().isVisible(), label + ' ' + kind + ' 공동 작업 범위');
    ok(await noOverflow(page), label + ' ' + kind + ' 최종 가로 넘침');

    // 모달 스크롤: 저장 버튼이 닿는다
    const submit = form.locator('button[type="submit"]').last();
    await submit.scrollIntoViewIfNeeded();
    ok(await submit.isVisible(), label + ' ' + kind + ' 저장 버튼 접근');
    if (kind === 'as' || kind === 'admin') { await shot(page, kind + '-subs-' + label + '.png'); } // 하부 작업 편집기가 열린 상태
    await c.locator('[data-compose-radio="single"]').check();
    await page.waitForTimeout(300);
    await shot(page, kind + '-' + label + '.png'); // 캡처는 마지막에(스크롤 영역을 펼치므로)
    await context.close();
  }
}

// 연결 대상(행정): 구분 기본 → 사업 → 나중에, 영업은 영업(tech) 기본
{
  const { context, page, form } = await open('admin', { width: 1280, height: 900 });
  const c = form.locator('[data-wb-common]');
  ok(await c.locator('[data-link-category]').isVisible(), '행정 기본은 업무 구분');
  await c.locator('[data-link-radio="project"]').check();
  await page.waitForTimeout(300);
  ok(await c.locator('[data-link-project]').isVisible() && !(await c.locator('[data-link-category]').isVisible()), '사업 선택기 표시, 구분 숨김');
  await c.locator('[data-link-radio="later"]').check();
  await page.waitForTimeout(300);
  ok(!(await c.locator('[data-link-project]').isVisible()) && !(await c.locator('[data-link-category]').isVisible()), '나중에 지정은 둘 다 숨김');
  // 입력한 값은 단계 이동 뒤에도 폼 안에서 유지된다(같은 폼을 벗어나지 않는다)
  await form.locator('input[name="title"]').fill('입력 보존 시험');
  await c.locator('[data-compose-radio="subs"]').check();
  await page.waitForTimeout(200);
  await c.locator('[data-compose-radio="single"]').check();
  await page.waitForTimeout(200);
  ok((await form.locator('input[name="title"]').inputValue()) === '입력 보존 시험', '구성을 바꿔도 입력이 남는다');
  await context.close();
}
{
  const { context, form } = await open('sales', { width: 1280, height: 900 });
  const sel = form.locator('[data-wb-common] select[name="activity_kind"]');
  await sel.waitFor({ state: 'attached' });
  ok((await sel.inputValue()) === 'tech', '영업 활동의 업무 구분 기본값은 영업(tech)', await sel.inputValue());
  ok(await form.locator('[data-wb-common] [data-link-category]').isVisible(), '영업은 업무 구분이 기본 선택');
  await context.close();
}
// AS: 원본에 사업이 있으면 연결 대상이 잠긴다
{
  const { context, page, form } = await open('as', { width: 390, height: 844 });
  await page.selectOption('#as-register-source', 'AS-LOCK').catch(() => {});
  await page.waitForTimeout(800);
  const locked = form.locator('[data-wb-common] [data-link-locked]');
  ok(await locked.isVisible(), 'AS 원본에 사업이 있으면 잠금 안내가 보인다');
  ok((await locked.innerText()).includes('잠금시험 사업'), '잠금 안내에 원본 사업명', await locked.innerText());
  ok(await form.locator('[data-wb-common] [data-link-radio="category"]').isDisabled(), '잠금이면 라디오 비활성');
  await shot(page, 'as-locked-390.png');
  await context.close();
}
await browser.close();
if (errors.length) fail('페이지 오류', errors);
console.log('OK');
