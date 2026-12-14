import assert from 'node:assert/strict';

// Only the test binary mounts this route on the current viewport's private server.
// Reload to make the new tenant selectable, leaving scope and assertions to the journey.
export async function seedUsage(page, origin, token) {
  assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/);
  assert.ok(token, 'usage fixture requires the local test server');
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
