import assert from 'node:assert/strict';

// The expected storage schema is declared by the candidate binary's
// deployment contract and passed in by the Go journey. It must never be a
// second hardcoded literal in the browser driver.
export function declaredSchema(raw) {
  const value = String(raw ?? '').trim();
  assert.notEqual(value, '', 'candidate did not declare an expected storage schema');
  assert.match(value, /^[1-9][0-9]*$/, `expected storage schema must be a positive integer, got ${JSON.stringify(raw)}`);
  const schema = Number(value);
  assert.ok(Number.isSafeInteger(schema), 'expected storage schema is outside the safe integer range');
  return schema;
}

export function verifyStorageSchema(declared, health) {
  assert.equal(health?.storage_schema, declared, `storage schema mismatch: actual=${health?.storage_schema} expected=${declared}`);
  return declared;
}

export function verifyMigratedKeys(body) {
  assert.ok(Array.isArray(body?.items), 'current Key collection must contain items');
  assert.equal(body.items.length, 2, 'migrated Key count');
  assert.equal(body.total, 2, 'migrated Key total');
  assert.equal(body.items.find(key => key.name === 'migration-enabled')?.enabled, true, 'enabled Key preserved');
  assert.equal(body.items.find(key => key.name === 'migration-disabled')?.enabled, false, 'disabled Key preserved');
}
