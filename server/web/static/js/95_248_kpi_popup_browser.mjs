// 95-248 주간 업무 보고서: KPI 박스를 누르면 팝업(표)이 뜨고, 닫기·Esc·바깥 클릭으로 닫히며, 표의 제목 링크가 있다.
import { createRequire } from 'node:module';
import fs from 'node:fs';
const require = createRequire(import.meta.url);
const base = process.env.BASE_URL, cookie = process.env.AUTH_COOKIE;
const shotDir = process.env.SCREENSHOT_DIR || '.';
const W = '/stats/company-weekly?week=2026-10-26&org=O03&edit=0';
async function launch() {
  const { chromium } = require('playwright'); let last = null;
  for (const extra of [{ channel: 'chrome' }, {}]) { try { return await chromium.launch(Object.assign({ headless: true }, extra)); } catch (e) { last = e; } }
  throw last;
}
function fail(m, x) { console.error('FAIL:', m, x === undefined ? '' : JSON.stringify(x)); process.exit(1); }
function ok(c, m, x) { if (!c) fail(m, x); }
async function settle(loc, state) { try { await loc.waitFor({ state, timeout: 2500 }); return true; } catch (e) { return false; } }
fs.mkdirSync(shotDir, { recursive: true });
const browser = await launch();
for (const [label, vp] of [['1440', { width: 1440, height: 900 }], ['390', { width: 390, height: 844 }]]) {
  const context = await browser.newContext({ viewport: vp });
  const u = new URL(base);
  await context.addCookies([{ name: 'token', value: cookie, url: base }, { name: 'token', value: cookie, domain: u.hostname, path: '/' }]);
  const page = await context.newPage();
  page.on('pageerror', (e) => console.error('pageerror:', e.message));
  await page.goto(base + W, { waitUntil: 'load' });
  const box = page.locator('[data-weekly-kpi="사업 업무"]');
  const modal = box.locator('[data-weekly-kpi-modal]');
  ok(!(await modal.isVisible()), label + ' 처음부터 팝업이 열려 있다');
  await box.locator('[data-weekly-kpi-toggle]').click();
  ok(await settle(modal, 'visible'), label + ' 박스를 눌러도 팝업이 안 열린다');
  // 1단계: 사업 목록(사업 이름·건수), 표는 아직 없다
  const projects = modal.locator('[data-weekly-kpi-project]');
  ok((await projects.count()) >= 1, label + ' 1단계 팝업에 사업이 없다');
  ok(/\d+건/.test(await projects.first().innerText()), label + ' 사업 옆에 건수가 없다');
  const sub = box.locator('[data-weekly-kpi-sub]').first();
  ok(!(await sub.isVisible()), label + ' 2단계 팝업이 처음부터 열려 있다');
  // 사업을 누르면 사업 화면으로 가지 않고 그 사업의 작업 목록 팝업이 뜬다
  const urlBefore = page.url();
  await projects.first().click();
  ok(await settle(sub, 'visible'), label + ' 사업을 눌러도 작업 목록 팝업이 안 열린다');
  ok(page.url() === urlBefore, label + ' 사업을 눌렀더니 화면이 이동했다');
  const rows = await sub.locator('[data-weekly-kpi-rows] tr').count();
  ok(rows >= 1, label + ' 작업 목록에 줄이 없다', rows);
  ok((await sub.locator('[data-weekly-kpi-row-link]').count()) >= 1, label + ' 작업 링크가 없다');
  ok(/번호/.test(await sub.locator('thead').innerText()), label + ' 표 머리글 없음');
  await page.screenshot({ path: shotDir + '/kpi-popup-' + label + '.png' });
  // 「← 사업 목록」으로 1단계로 돌아온다
  await sub.locator('[data-weekly-kpi-back]').click();
  ok(await settle(sub, 'hidden'), label + ' 사업 목록으로 안 돌아온다');
  ok(await modal.isVisible(), label + ' 1단계 팝업이 닫혔다');
  // 다시 열고 Esc: 먼저 2단계만 닫힌다
  await projects.first().click();
  await settle(sub, 'visible');
  await page.keyboard.press('Escape');
  ok(await settle(sub, 'hidden'), label + ' Esc 로 2단계가 안 닫힌다');
  ok(await modal.isVisible(), label + ' Esc 한 번에 1단계까지 닫혔다');
  await modal.locator('[data-weekly-kpi-close]').click();
  ok(await settle(modal, 'hidden'), label + ' 닫기가 안 먹는다');
  await box.locator('[data-weekly-kpi-toggle]').click();
  await settle(modal, 'visible');
  await page.keyboard.press('Escape');
  ok(await settle(modal, 'hidden'), label + ' Esc 로 안 닫힌다');
  await box.locator('[data-weekly-kpi-toggle]').click();
  await settle(modal, 'visible');
  await modal.click({ position: { x: 5, y: 5 } });
  ok(await settle(modal, 'hidden'), label + ' 바깥 클릭으로 안 닫힌다');
  await context.close();
}
await browser.close();
console.log('OK 95-248 KPI popup');
