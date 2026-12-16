// 95-272: 결재할 문서 상세 스크린샷(1280·390) + 모바일 가로 스크롤 검사.
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const base = process.env.BASE_URL;
const cookie = process.env.HEAD_COOKIE;
const shotDir = process.env.SCREENSHOT_DIR || '.';
const tag = process.env.SHOT_TAG || 'after';
const paths = JSON.parse(process.env.PATHS || '{}');
const { chromium } = require('playwright');
let browser;
for (const extra of [{ channel: 'chrome' }, {}]) {
  try { browser = await chromium.launch(Object.assign({ headless: true }, extra)); break; } catch (e) { /* next */ }
}
if (!browser) { console.error('브라우저 실행 실패'); process.exit(1); }
let bad = 0;
for (const [vpName, vp] of [['1280', { width: 1280, height: 900 }], ['390', { width: 390, height: 844 }]]) {
  const context = await browser.newContext({ viewport: vp });
  const u = new URL(base);
  await context.addCookies([{ name: 'token', value: cookie, url: base }, { name: 'token', value: cookie, domain: u.hostname, path: '/' }]);
  const page = await context.newPage();
  for (const [name, p] of Object.entries(paths)) {
    await page.goto(base + p, { waitUntil: 'networkidle' });
    await page.screenshot({ path: `${shotDir}/${tag}-${name}-${vpName}.png`, fullPage: true });
    const over = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1);
    if (vpName === '390' && over) { console.error('가로 스크롤 발생', name); bad++; }
  }
  await context.close();
}
await browser.close();
process.exit(bad ? 1 : 0);
