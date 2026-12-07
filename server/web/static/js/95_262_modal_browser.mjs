// 95-262 #10·#12③: 새 업무 등록 모달 — 드래그·Esc·닫기 확인·임시 보관 복원·모달 안 오류. 1280 / 390.
import { createRequire } from 'node:module';
import fs from 'node:fs';
import path from 'node:path';
const require = createRequire(import.meta.url);
const base = process.env.BASE_URL, cookie = process.env.AUTH_COOKIE;
const shotDir = process.env.SCREENSHOT_DIR || '.';
async function launch() {
  const { chromium } = require('playwright'); let last = null;
  for (const extra of [{ channel: 'chrome' }, {}]) { try { return await chromium.launch(Object.assign({ headless: true }, extra)); } catch (e) { last = e; } }
  throw last;
}
function fail(m, x) { console.error('FAIL:', m, x === undefined ? '' : JSON.stringify(x)); process.exit(1); }
function ok(c, m, x) { if (!c) fail(m, x); }
fs.mkdirSync(shotDir, { recursive: true });
const browser = await launch();
async function session(vp) {
  const context = await browser.newContext({ viewport: vp });
  const u = new URL(base);
  await context.addCookies([{ name: 'token', value: cookie, url: base }, { name: 'token', value: cookie, domain: u.hostname, path: '/' }]);
  const page = await context.newPage();
  await page.addInitScript((t) => { document.cookie = 'token=' + t + '; path=/'; }, cookie);
  page.on('pageerror', (e) => console.error('pageerror:', e.message));
  page.on('console', (m) => { if (m.type() === 'error') console.error('console:', m.text()); });
  return { context, page };
}
const dlg = (page) => page.locator('[data-new-work-dialog]');
async function openForm(page) {
  await page.goto(base + '/workboard/board?view=sched&range=day&auto=0&date=' + new Date().toISOString().slice(0, 10) + '', { waitUntil: 'load' });
  await page.locator('[data-new-work]').first().click();
  await dlg(page).waitFor({ state: 'visible', timeout: 10000 });
  await dlg(page).locator('[role="radio"][data-kind="admin"]').click();
  await dlg(page).getByRole('button', { name: /다음 단계/ }).click();
  const title = dlg(page).locator('#new-work-form-slot input[name="title"]').first();
  await title.waitFor({ state: 'visible', timeout: 10000 });
  await page.waitForTimeout(700); // 기준값을 잡는 시간
  return title;
}
async function run(vp, tag) {
  const { context, page } = await session(vp);
  let dialogs = [];
  let answer = false;
  page.on('dialog', async (d) => { dialogs.push(d.message()); answer ? await d.accept() : await d.dismiss(); });
  await page.evaluate(() => { try { sessionStorage.clear(); } catch (e) {} }).catch(() => {});

  let title = await openForm(page);
  // 입력 없이 Esc → 확인 없이 닫힌다.
  await page.keyboard.press('Escape');
  await page.waitForTimeout(300);
  ok(!(await dlg(page).isVisible()) && dialogs.length === 0, '입력 없을 때 Esc 는 확인 없이 닫힘', dialogs);

  title = await openForm(page);
  await title.fill('작성 중인 제목');
  // ① 입력칸에서 눌러 배경에서 놓아도 닫히지 않는다.
  const tb = await title.boundingBox();
  await page.mouse.move(tb.x + 20, tb.y + tb.height / 2);
  await page.mouse.down();
  await page.mouse.move(3, 3, { steps: 6 });
  await page.mouse.up();
  await page.waitForTimeout(300);
  ok(await dlg(page).isVisible(), '입력칸 드래그 후 배경에서 놓아도 모달 유지');
  // 배경을 눌렀다 놓으면 확인을 묻고, 취소하면 유지된다.
  answer = false;
  await page.mouse.click(3, 3);
  await page.waitForTimeout(300);
  ok(dialogs.some((m) => m.includes('작성 중인 내용이 사라집니다')) && await dlg(page).isVisible(), '입력 있을 때 배경 닫기는 확인 후 취소하면 유지', dialogs);
  ok(await title.inputValue() === '작성 중인 제목', '취소해도 입력값 유지');
  // ③ Esc 도 같은 확인. ④ 확인하면 닫힌다.
  dialogs = [];
  await page.keyboard.press('Escape');
  await page.waitForTimeout(300);
  ok(dialogs.length === 1 && await dlg(page).isVisible(), 'Esc 도 확인을 묻는다', dialogs);
  await page.screenshot({ path: path.join(shotDir, `95-262-modal-${tag}.png`) });

  // 새로고침(입력이 사라지는 경우) → 다시 열면 복원된다. 임시 보관은 입력 때 이미 저장돼 있다.
  await page.waitForTimeout(500);
  await page.reload({ waitUntil: 'load' });
  await page.locator('[data-new-work]').first().click();
  const restored = dlg(page).locator('#new-work-form-slot input[name="title"]').first();
  await restored.waitFor({ state: 'visible', timeout: 10000 });
  await page.waitForTimeout(900);
  ok(await restored.inputValue() === '작성 중인 제목', '새로고침 뒤 다시 열면 입력 복원', await restored.inputValue());
  ok(await dlg(page).locator('[data-nw-draft-note]').isVisible(), '복원 안내가 보인다');
  await page.screenshot({ path: path.join(shotDir, `95-262-modal-restored-${tag}.png`) });

  // ② 열린 담당자 선택 패널에서 Esc 는 패널만 닫고 모달은 유지한다(확인창도 뜨지 않는다).
  const picker = dlg(page).locator('[data-assignee-picker] > button').first();
  if (await picker.count()) {
    dialogs = [];
    await picker.click();
    const panel = dlg(page).locator('[data-popup-panel]').first();
    await panel.waitFor({ state: 'visible', timeout: 5000 });
    await page.keyboard.press('Escape');
    await page.waitForTimeout(300);
    ok(!(await panel.isVisible()) && await dlg(page).isVisible() && dialogs.length === 0, '열린 패널 Esc 는 패널만 닫고 모달 유지', dialogs);
    console.log('picker-esc ok');
  } else { console.log('picker-esc skipped (no picker)'); }

  // ⑤ 저장 실패(오류 주소로 되돌아옴) → 화면 이동 없이 모달 안에 이유를 보이고 입력값을 유지한다.
  await page.route('**/workboard/tasks', (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    return route.fulfill({ status: 303, headers: { Location: '/workboard/board?err=project_required' } });
  });
  await dlg(page).locator('#new-work-form-slot button[type="submit"]').first().click();
  const errBox = dlg(page).locator('[data-nw-inline-error]');
  await errBox.waitFor({ state: 'visible', timeout: 10000 });
  ok((await errBox.innerText()).includes('사업을 선택'), '모달 안 오류 문구', await errBox.innerText());
  ok(await dlg(page).isVisible() && await restored.inputValue() === '작성 중인 제목', '오류 뒤에도 모달과 입력값 유지');
  await page.screenshot({ path: path.join(shotDir, `95-262-modal-error-${tag}.png`) });

  // 확인하고 닫으면 임시 보관본도 지워진다.
  answer = true;
  await page.keyboard.press('Escape');
  await page.waitForTimeout(400);
  ok(!(await dlg(page).isVisible()), '확인하면 닫힌다');
  ok(await page.evaluate(() => sessionStorage.getItem('wb-new-work-draft-v1')) === null, '닫은 뒤 임시 보관본 삭제');
  await context.close();
}
await run({ width: 1280, height: 900 }, '1280');
await run({ width: 390, height: 844 }, '390');
await browser.close();
console.log('OK');
