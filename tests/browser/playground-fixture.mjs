import assert from 'node:assert/strict';

// Test-only seed for focused playground journeys: creates an isolated tenant
// with a callable chat model pointing at the journey's controlled loopback
// upstream, plus a second isolated tenant for cross-tenant switches. All
// records live in the journey's own temporary SQLite; no product code path or
// real provider is involved.
export async function seedPlayground(page, origin, upstreamUrl, width) {
  assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/);
  assert.match(String(upstreamUrl), /^http:\/\/127\.0\.0\.1:\d+\/v1$/, 'focused playground fixture requires the controlled upstream');
  const session = await (await page.request.get(origin + '/admin/api/session')).json();
  assert.ok(session.csrf, 'focus playground seed requires the logged-in session');
  let sequence = 0;
  const headers = () => ({
    'X-CSRF-Token': session.csrf,
    Origin: origin,
    'Idempotency-Key': `focus-playground-${width}-${Date.now()}-${++sequence}`,
  });
  const write = async (method, path, data, expected = 201) => {
    const url = origin + '/admin/api/' + path;
    const options = {headers: headers(), data};
    const response = method === 'PUT' ? await page.request.put(url, options) : await page.request.post(url, options);
    assert.equal(response.status(), expected, `${method} ${path} failed: ${await response.text()}`);
    return response.json();
  };
  const suffix = `${width}-${Date.now()}`;
  const tenant = (await write('POST', 'tenants', {name: `Focus Playground ${suffix}`})).id;
  const otherTenant = (await write('POST', 'tenants', {name: `Focus Playground Other ${suffix}`})).id;
  const upstream = await write('POST', 'upstreams', {
    name: `Focus Controlled ${suffix}`,
    source_kind: 'self_hosted',
    url: upstreamUrl,
    token: 'controlled-focus-upstream',
    enabled: true,
  });
  const model = `focus-chat-${suffix}`;
  await write('POST', 'models', {
    alias: model,
    kind: 'chat',
    enabled: true,
    candidates: [{upstream_id: upstream.id, remote_model: 'controlled-model', enabled: true, priority: 0, weight: 1}],
  });
  await write('PUT', `models/${model}/tenant-grants`, {tenants: [tenant, otherTenant]}, 200);
  await write('POST', `models/${model}/prices`, {
    prices: [{upstream_id: upstream.id, cost_input_rate: 1000000, cost_output_rate: 1000000, tenant_input_rate: 1000000, tenant_output_rate: 1000000}],
  });
  const key = await write('POST', `tenants/${tenant}/keys`, {
    name: `Focus Key ${suffix}`,
    application: 'Focus browser',
    enabled: true,
    models: [model],
    diagnostic_members: [],
  });
  const otherKey = await write('POST', `tenants/${otherTenant}/keys`, {
    name: `Focus Other Key ${suffix}`,
    application: 'Focus browser',
    enabled: true,
    models: [model],
    diagnostic_members: [],
  });
  await page.reload();
  await page.locator('#workspace').waitFor({state: 'visible'});
  await page.locator('#tenant option[value="' + tenant + '"]').waitFor({state: 'attached'});
  return {tenant, otherTenant, model, upstream, key, otherKey};
}
