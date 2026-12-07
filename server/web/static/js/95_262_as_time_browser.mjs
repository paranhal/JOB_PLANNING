// 95-262 #11: 조치 작업 시간이 일정표에 반영된 화면 캡처. 1280 / 390.
import { createRequire } from 'node:module';
import fs from 'node:fs';
import path from 'node:path';
const require = createRequire(import.meta.url);
const base = process.env.BASE_URL, cookie = process.env.AUTH_COOKIE, date = process.env.DAY;
const shotDir = process.env.SCREENSHOT_DIR || '.';
const { chromium } = require('playwright');
let browser, last;
for (const extra of [{ channel: 'chrome' }, {}]) { try { browser = await chromium.launch(Object.assign({ headless: true }, extra)); break; } catch (e) { last = e; } }
if (!browser) throw last;
fs.mkdirSync(shotDir, { recursive: true });
for (const [vp, tag] of [[{ width: 1280, height: 900 }, '1280'], [{ width: 390, height: 844 }, '390']]) {
  const context = await browser.newContext({ viewport: vp });
  const u = new URL(base);
  await context.addCookies([{ name: 'token', value: cookie, url: base }]);
  const page = await context.newPage();
  await page.goto(`${base}/workboard/board?view=sched&range=day&auto=0&date=${date}`, { waitUntil: 'load' });
  await page.waitForTimeout(600);
  await page.evaluate(() => { const el = document.querySelector('[data-start-time]'); if (el) el.scrollIntoView({ block: 'center' }); });
  const info = await page.evaluate(() => {
    const el = [...document.querySelectorAll('[data-start-time]')].find((n) => n.dataset.kind === 'task' || /AS|게이트|가나/.test((n.textContent || '') + (n.dataset.title || '')));
    return el ? { start: el.dataset.startTime, end: el.dataset.endTime, duration: el.dataset.duration } : null;
  });
  console.log('card', JSON.stringify(info));
  if (!info || info.start !== '13:00' || info.end !== '14:00') { console.error('FAIL: 카드 시각이 13:00~14:00 이 아니다', info); process.exit(1); }
  await page.screenshot({ path: path.join(shotDir, `95-262-as-time-${tag}.png`), fullPage: false });
  console.log('shot', tag);
  await context.close();
}
await browser.close();
