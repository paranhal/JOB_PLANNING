// 95-227 §7 브라우저: 보고서 회의일 열기 → 헤더(실적·회의 주차 병기, 기간), 이전/다음 주 이동, 엑셀 저장 파일명(실적 주차).
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const base = process.env.BASE_URL, cookie = process.env.AUTH_COOKIE;
async function launch() {
  const { chromium } = require('playwright'); let last = null;
  for (const extra of [{ channel: 'chrome' }, {}]) { try { return await chromium.launch(Object.assign({ headless: true }, extra)); } catch (e) { last = e; } }
  throw last;
}
function fail(m, x) { console.error('FAIL:', m, x === undefined ? '' : JSON.stringify(x)); process.exit(1); }
function ok(c, m, x) { if (!c) fail(m, x); }
const browser = await launch();
const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
const u = new URL(base);
await context.addCookies([{ name: 'token', value: cookie, url: base }, { name: 'token', value: cookie, domain: u.hostname, path: '/' }]);
const page = await context.newPage();
page.on('pageerror', (e) => console.error('pageerror:', e.message));
await page.goto(base + '/stats/company-weekly?week=2026-10-26&org=O03&edit=0', { waitUntil: 'load' });
const labels = await page.locator('[data-weekly-week-labels]').innerText();
ok(/10월 4주차\(실적\)/.test(labels) && /10월 5주차\(회의\)/.test(labels), '실적·회의 주차가 병기되지 않았다', labels);
const period = await page.locator('[data-weekly-period-label]').innerText();
ok(/실적 10\.19\(월\)~10\.25\(일\)/.test(period) && /회의일 10\/26/.test(period), '기간·회의일 문구', period);
const nav = await page.locator('[data-weekly-week-meeting]').innerText();
ok(/실적/.test(nav), '주 이동 줄에 실적 기간이 없다', nav);
// 이전 주 ‹
await Promise.all([page.waitForURL(/week=2026-10-19/), page.locator('a:text-is("‹")').first().click()]);
ok(/회의일 10\/19/.test(await page.locator('[data-weekly-period-label]').innerText()), '이전 주 헤더');
// 다음 주 › 두 번 → 11/02
await Promise.all([page.waitForURL(/week=2026-10-26/), page.locator('a:text-is("›")').first().click()]);
await Promise.all([page.waitForURL(/week=2026-11-02/), page.locator('a:text-is("›")').first().click()]);
ok(/회의일 11\/2/.test(await page.locator('[data-weekly-period-label]').innerText()), '다음 주 헤더');
// 엑셀 저장 파일명(실적 주차 기준)
await page.goto(base + '/stats/company-weekly?week=2026-10-26&org=O03&edit=0', { waitUntil: 'load' });
await page.locator('summary:has-text("엑셀·HWPX 저장")').click();
const href = await page.locator('a[href*="/stats/company-weekly/export?"]').first().getAttribute('href');
ok(/week=2026-10-26/.test(href || ''), '엑셀 링크가 같은 회의일을 넘기지 않는다', href);
const res = await page.request.get(base + href);
const cd = res.headers()['content-disposition'] || '';
ok(res.status() === 200 && /w4/.test(cd) && !/5주차/.test(decodeURIComponent(cd)), '엑셀 파일명이 실적 주차(4주차) 기준이 아니다', cd);
await browser.close();
console.log('OK 95-227 header/nav/export');
