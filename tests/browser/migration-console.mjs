import assert from 'node:assert/strict';
import {chromium} from 'playwright';
import {declaredSchema, verifyMigratedKeys, verifyStorageSchema} from './migration-contract.mjs';

const origin = process.env.RELAY_LEGACY_URL;
const password = process.env.RELAY_LEGACY_PASSWORD ?? '';
const expectedSchema = declaredSchema(process.env.RELAY_EXPECTED_SCHEMA);
const fromSchema = process.env.RELAY_MIGRATION_FROM ?? 'unknown';
const browser = await chromium.launch({headless: true});
let stage = 'health';
const diagnostic = {health_status: null, schema: null, document_status: null, document_type: null, login_status: null, session_status: null, tenants_status: null, keys_status: null, key_count: null, overview_status: null, key_create_status: null, failure: null};
function sanitized(error) {
  const message = error instanceof Error ? `${error.name}: ${error.message}` : String(error);
  const redacted = password ? message.split(password).join('[redacted]') : message;
  return redacted.slice(0, 400);
}
try {
  for (const width of [1280, 1440, 390]) {
    stage = `health-${width}`;
    for (const name of Object.keys(diagnostic)) diagnostic[name] = null;
    const context = await browser.newContext({viewport: {width, height: 900}});
    try {
      const health = await context.request.get(origin + '/healthz');
      diagnostic.health_status = health.status();
      assert.equal(health.status(), 200);
      const healthBody = await health.json();
      const schema = healthBody.storage_schema;
      diagnostic.schema = Number.isSafeInteger(schema) ? schema : null;
      verifyStorageSchema(expectedSchema, healthBody);
      const page = await context.newPage();
      page.on('response', response => {
        const path = new URL(response.url()).pathname;
        if (response.request().resourceType() === 'document' && path === '/admin/') {
          diagnostic.document_status = response.status();
          diagnostic.document_type = response.headers()['content-type'] ?? null;
        }
        if (path === '/admin/api/login') diagnostic.login_status = response.status();
        if (path === '/admin/api/session') diagnostic.session_status = response.status();
        if (path === '/admin/api/tenants') diagnostic.tenants_status = response.status();
      });
      stage = `login-${width}`;
      await page.goto(origin + '/admin/');
      await page.getByLabel('账号', {exact: true}).fill('admin');
      await page.getByLabel('密码', {exact: true}).fill(password);
      await page.getByRole('button', {name: '登录', exact: true}).click();
      await page.locator('#workspace').waitFor({state: 'visible'});
      await page.getByLabel('当前租户').selectOption('legacy');
      if (width === 390) await page.getByRole('button', {name: '菜单', exact: true}).click();
      stage = `keys-navigation-${width}`;
      await page.locator('#navigation').getByRole('button', {name: 'API Keys', exact: true}).click();
      await page.locator('#content').getByText('正在读取当前范围…').waitFor({state: 'hidden'});
      await page.getByRole('row').filter({hasText: 'migration-enabled'}).waitFor();
      await page.getByRole('row').filter({hasText: 'migration-disabled'}).waitFor();
      stage = `keys-http-${width}`;
      const keys = await context.request.get(origin + '/admin/api/tenants/legacy/keys');
      diagnostic.keys_status = keys.status();
      assert.equal(keys.status(), 200);
      const body = await keys.json();
      stage = `keys-contract-${width}`;
      diagnostic.key_count = Array.isArray(body.items) ? body.items.length : null;
      verifyMigratedKeys(body);
      stage = `history-${width}`;
      const overview = await context.request.get(origin + '/admin/api/workspace/overview');
      diagnostic.overview_status = overview.status();
      assert.equal(overview.status(), 200);
      assert.ok((await overview.json()).legacy_pending_requests > 0);
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1));
      console.log(`PASS migrated schema=${fromSchema}->${expectedSchema} native identity/keys/pending-history viewport=${width}`);
    } finally {
      await context.close();
    }
  }
  // New-object journey after the explicit production upgrade to the schema the
  // candidate declares. The legacy Key contract above still sees exactly the
  // two migrated Keys, so this runs once the per-width readback is complete. It
  // replaces the removed schema 2 native-UI check: the product console only
  // exists at the current console schema.
  stage = 'upgrade-new-object';
  {
    const context = await browser.newContext({viewport: {width: 1280, height: 900}});
    try {
      const page = await context.newPage();
      await page.goto(origin + '/admin/');
      await page.getByLabel('账号', {exact: true}).fill('admin');
      await page.getByLabel('密码', {exact: true}).fill(password);
      await page.getByRole('button', {name: '登录', exact: true}).click();
      await page.locator('#workspace').waitFor({state: 'visible'});
      await page.getByLabel('当前租户').selectOption('legacy');
      await page.locator('#navigation').getByRole('button', {name: 'API Keys', exact: true}).click();
      await page.locator('#content').getByText('正在读取当前范围…').waitFor({state: 'hidden'});
      stage = 'upgrade-new-object-create';
      await page.getByRole('button', {name: '创建Key', exact: true}).click();
      await page.getByLabel('名称', {exact: true}).fill('upgrade-new-key');
      await page.getByLabel('应用', {exact: true}).fill('migrated-console');
      const createResponse = page.waitForResponse(response => new URL(response.url()).pathname === '/admin/api/tenants/legacy/keys' && response.request().method() === 'POST');
      await page.getByRole('button', {name: '保存', exact: true}).click();
      const acknowledgement = await createResponse;
      diagnostic.key_create_status = acknowledgement.status();
      assert.equal(diagnostic.key_create_status, 201);
      const issued = await acknowledgement.json();
      assert.ok(typeof issued.key === 'string' && issued.key.length > 0);
      stage = 'upgrade-new-object-secret';
      await page.getByLabel('一次性API Key').waitFor();
      assert.equal(await page.getByLabel('一次性API Key').getAttribute('type'), 'password');
      await page.getByRole('button', {name: '关闭编辑', exact: true}).click();
      stage = 'upgrade-new-object-row';
      // Issuance shows the secret instead of reloading the page, so refresh
      // the current facts before asserting the new row is readable.
      await page.locator('#refresh').click();
      await page.getByRole('row').filter({hasText: 'upgrade-new-key'}).waitFor();
      stage = 'upgrade-new-object-http';
      const keys = await context.request.get(origin + '/admin/api/tenants/legacy/keys');
      assert.equal(keys.status(), 200);
      const body = await keys.json();
      assert.equal(body.items.length, 3);
      assert.ok(body.items.some(item => item.name === 'upgrade-new-key'));
      console.log(`PASS migrated schema=${fromSchema}->${expectedSchema} React console created a new Key after upgrade`);
    } finally {
      await context.close();
    }
  }
} catch (error) {
  diagnostic.failure = sanitized(error);
  console.error(JSON.stringify({suite: 'production-migration-console', stage, ...diagnostic, result: 'failed'}));
  throw new Error(`Production migration console failed at ${stage}; secret diagnostics withheld`);
} finally {
  await browser.close();
}
