import assert from 'node:assert/strict';

// The harness capability stays inside this test module: the generic focused
// runner only passes it to seedUsage, which records the private origin/token
// for the extra usage fixture helpers used by this journey. Neither value is
// placed on the page or in page-exposed storage.
let usageContext = null;

// Only the test binary mounts this route on the current viewport's private server.
// Reload to make the new tenant selectable, leaving scope and assertions to the journey.
export async function seedUsage(page, origin, token) {
  assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/);
  assert.ok(token, 'usage fixture requires the local test server');
  usageContext = {page, origin, token};
  const response = await page.request.post(origin + '/test/seed-usage', {
    headers: {'X-Test-Seed-Token':token}, maxRedirects:0,
  });
  assert.equal(response.status(), 200, 'usage fixture seed');
  const fixture = await response.json();
  assert.match(fixture.tenant, /^usage-fixture-[a-f0-9]+$/);
  await page.reload();
  await page.locator('#workspace').waitFor({state:'visible'});
  await page.locator('#tenant option[value="' + fixture.tenant + '"]').waitFor({state:'attached'});
  return fixture;
}

// Seeds one isolated tenant with multi-Key reconciliation data (same-name keys,
// rotation history, inactive keys, pending/zero/not-charged/big amounts, a
// missing-configuration Key ID and unknown attribution, plus more than one
// table page of rows). Reload so the new tenant is selectable; the caller owns
// scope selection and assertions.
export async function seedUsageKeys() {
  assert.ok(usageContext, 'seedUsageKeys requires a prior seedUsage call in the same journey');
  const {page, origin, token} = usageContext;
  const response = await page.request.post(origin + '/test/seed-usage-keys', {
    headers: {'X-Test-Seed-Token':token}, maxRedirects:0,
  });
  assert.equal(response.status(), 200, 'key usage fixture seed');
  const fixture = await response.json();
  assert.match(fixture.tenant, /^usage-keys-fixture-[a-f0-9]+$/);
  assert.ok(Array.isArray(fixture.rows) && fixture.rows.length > 25, 'key usage fixture rows');
  await page.reload();
  await page.locator('#workspace').waitFor({state:'visible'});
  await page.locator('#tenant option[value="' + fixture.tenant + '"]').waitFor({state:'attached'});
  return fixture;
}
