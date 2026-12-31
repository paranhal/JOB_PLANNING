import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const base = process.env.BASE_URL;
const cookie = process.env.AUTH_COOKIE;
const plan = process.env.PLAN_ID;
const xlsx = process.env.XLSX;
const shots = process.env.SHOT_DIR;
if (!base || !cookie || !plan || !xlsx) {
  console.error("BASE_URL/AUTH_COOKIE/PLAN_ID/XLSX 없음");
  process.exit(1);
}

async function launch() {
  const { chromium } = require("playwright");
  let last = null;
  for (const extra of [{ channel: "chrome" }, {}]) {
    try {
      return await chromium.launch(Object.assign({ headless: true }, extra));
    } catch (e) {
      last = e;
    }
  }
  throw last;
}

const browser = await launch();
function fail(msg, extra) {
  console.error(msg, extra || "");
  process.exit(1);
}
try {
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  await context.addCookies([{ name: "token", value: cookie, url: base }]);
  const page = await context.newPage();
  const errors = [];
  const dialogs = [];
  page.on("pageerror", (e) => errors.push(String(e)));
  page.on("dialog", (d) => { dialogs.push(d.message()); d.accept(); });
  const body = () => page.locator("body").innerText();
  const shot = async (name) => { if (shots) await page.screenshot({ path: shots + "/" + name + ".png", fullPage: true }); };

  // 8. 사업 선택 → 일부 해제 → 신규 추가 → 가져오기 → 자동 배정 → 사업 표시
  await page.goto(base + "/maintenance/import?org=O01&year=2027");
  await page.check('input[name="src"][value="PA"]');
  await page.check('input[name="src"][value="PB"]');
  await page.click("#mnt-import-sources button[type=submit]");
  await page.waitForSelector("#pick-import");
  await page.uncheck('input[name="site"][value="s|PA|c2"]');
  const total = await page.locator("#mnt-import-apply [data-pick-total]").innerText();
  if (total.trim() !== "2") fail("선택 수", total);
  await page.fill("#pick-import [data-pick-q]", "ㄱㄴ");
  const visible = await page.locator("#pick-import [data-pick-row]:visible").count();
  if (visible !== 2) fail("초성 검색", String(visible));
  await page.fill("#pick-import [data-pick-q]", "");
  await page.click("#mnt-import-apply summary");
  await page.fill('input[name="new_name"]', "새도서관");
  await page.fill('input[name="new_sido"]', "세종");
  await page.locator('input[name="new_product"]').first().check();
  await shot("95-294-import");
  await page.click("#mnt-import-apply button[type=submit]");
  await page.waitForURL(/ok=/);
  if (!(await body()).includes("점검 사이트 3곳을 등록했습니다")) fail("가져오기 결과", await body());
  if (!dialogs.some((m) => m.includes("2027년 사업A"))) fail("사업별 곳수 확인", dialogs.join("|"));

  // 9. 양식 다운로드 → 필수 누락 행 포함 업로드 → 적용
  await page.goto(base + "/maintenance/import/xlsx?org=O01&year=2027");
  const tpl = await context.request.get(base + "/maintenance/import/template.xlsx?org=O01&year=2027");
  if (tpl.status() !== 200) fail("양식", String(tpl.status()));
  await page.setInputFiles('input[name="file"]', xlsx);
  await page.click("#mnt-xlsx-upload button[type=submit]");
  await page.waitForSelector("#pick-xlsx");
  if (!(await body()).includes("3행: 시·도 없음")) fail("오류 행", await body());
  await page.check('#pick-xlsx input[name="create"]');
  await shot("95-294-xlsx");
  await page.click("#mnt-xlsx-apply button[type=submit]");
  await page.waitForURL(/ok=/);
  if (!(await body()).includes("점검 사이트 1곳을 등록했습니다")) fail("엑셀 적용", await body());

  await page.goto(base + "/maintenance/" + plan + "/generate?year=2027&month=1");
  await shot("95-294-generate");
  await page.locator('form[action="/maintenance/' + plan + '/generate"] button[type=submit]').first().click();
  await page.waitForLoadState("networkidle");
  await page.goto(base + "/maintenance/" + plan + "?view=list&month=1");
  const listed = await body();
  await shot("95-294-list");
  for (const want of ["2027년 사업A", "2027년 사업B"]) if (!listed.includes(want)) fail("사업 표시 " + want, listed.slice(0, 3000));

  // 10. 2027년 1월 삭제 미리보기 → 삭제
  await page.goto(base + "/maintenance/" + plan + "/manage");
  await page.selectOption('#mnt-bulk-delete select[name="month"]', "1");
  await page.locator("#mnt-bulk-delete form").first().locator("button[type=submit]").click();
  await page.waitForSelector("#pick-delete");
  await shot("95-294-delete");
  await page.click("#mnt-delete-form button[type=submit]");
  await page.waitForURL(/ok=/);
  if (!(await body()).includes("삭제했습니다")) fail("삭제", await body());

  if (errors.length) fail("JS 오류", errors.join("\n"));
  console.log("ok", dialogs.join(" / ").replace(/\n/g, ", "));
} finally {
  await browser.close();
}
