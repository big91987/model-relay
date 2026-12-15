import {seedUsage} from './usage-fixture.mjs';
import {seedPlayground as seedPlaygroundFixture} from './playground-fixture.mjs';
import assert from 'node:assert/strict';
import {mkdir, mkdtemp} from 'node:fs/promises';
import {basename} from 'node:path';
import {pathToFileURL} from 'node:url';
import {chromium} from 'playwright';

const [, , file, rawWidth] = process.argv;
const width = Number(rawWidth);
const origin = process.env.RELAY_CONSOLE_ORIGIN;
const password = process.env.RELAY_CONSOLE_PASSWORD;
const token = process.env.RELAY_CONSOLE_SEED_TOKEN;
delete process.env.RELAY_CONSOLE_PASSWORD;
delete process.env.RELAY_CONSOLE_SEED_TOKEN;
assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/);
assert.ok(password && [1280, 1440, 390].includes(width));
const {default: exercise} = await import(pathToFileURL(file));
assert.equal(typeof exercise, 'function', 'export a default async function for the page');
const browser = await chromium.launch({headless: true});
try {
  const page = await browser.newPage({viewport: {width, height: 900}, colorScheme: 'light'});
  const faults = [];
  page.on('pageerror', () => faults.push('page error'));
  await page.route('**/*', route => {
    const url = new URL(route.request().url());
    if (url.origin === origin || ['blob:', 'data:'].includes(url.protocol)) return route.continue();
    faults.push('unexpected external request');
    return route.abort();
  });
  const response = await page.goto(origin + '/admin/');
  assert.equal(response.status(), 200);
  await page.getByLabel('账号', {exact: true}).fill('admin');
  await page.getByLabel('密码', {exact: true}).fill(password);
  await page.getByRole('button', {name:'登录', exact:true}).click();
  await page.locator('#workspace').waitFor({state:'visible'});
  const nav = async title => {
    if (width === 390 && !await page.locator('#sidebar.open').count()) {
      await page.getByRole('button', {name:'菜单', exact:true}).click();
    }
    await page.locator('#navigation').getByRole('button', {name:title, exact:true}).click();
    await page.locator('#page-title').filter({hasText:title}).waitFor();
    await page.locator('#content').getByText('正在读取当前范围…').waitFor({state:'hidden'});
  };
  await mkdir('test-results/focus', {recursive:true});
  const dir = await mkdtemp('test-results/focus/' + basename(file, '.mjs') + '-' + width + '-');
  let shots = 0, checks = 0;
  const capture = async () => {
    const path = dir + '/' + (++shots) + '.png';
    await page.screenshot({path, fullPage:true, mask:[page.locator('.secret,input[type=password]')]});
    console.log('FOCUS_IMAGE ' + path);
  };
  const check = (condition, label) => {
    assert.equal(condition, true, label);
    checks++;
  };
  try {
    await exercise({
      page, nav, width, capture, check,
      seedUsage: () => seedUsage(page, origin, token),
      upstream: process.env.RELAY_FOCUS_UPSTREAM ?? '',
      seedPlayground: () => seedPlaygroundFixture(page, origin, process.env.RELAY_FOCUS_UPSTREAM ?? '', width),
    });
    assert.ok(checks > 0, 'missing page check(condition, label)');
    assert.deepEqual(faults, []);
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'page overflows');
    if (!shots) await capture();
  } catch (error) {
    if (!shots) await capture().catch(() => {});
    throw error;
  }
  console.log(JSON.stringify({suite:'focused',file,width,checks,shots,result:'passed'}));
} finally {
  await browser.close();
}
