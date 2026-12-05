import assert from 'node:assert/strict';
import test from 'node:test';
import {declaredSchema, verifyMigratedKeys, verifyStorageSchema} from './migration-contract.mjs';

const items = [{name: 'migration-enabled', enabled: true}, {name: 'migration-disabled', enabled: false}];

test('migration driver consumes the current paginated Key contract', () => {
  verifyMigratedKeys({items, total: 2, page: 1, page_size: 25});
});

for (const [name, body] of Object.entries({
  obsolete_data: {data: items, total: 2},
  missing_key: {items: items.slice(0, 1), total: 2},
  additional_key: {items: [...items, {name: 'unexpected'}], total: 3},
  wrong_total: {items, total: 3},
  disabled_changed: {items: [items[0], {...items[1], enabled: true}], total: 2},
  enabled_changed: {items: [{...items[0], enabled: false}, items[1]], total: 2},
  missing_identity: {items: [items[0], {name: 'unexpected', enabled: false}], total: 2}
})) {
  test(`migration driver rejects ${name} without exposing collection values`, () => {
    assert.throws(() => verifyMigratedKeys(body), error => error.name === 'AssertionError' && !error.message.includes('unexpected'));
  });
}

test('declaredSchema accepts a positive integer declaration', () => {
  assert.equal(declaredSchema('12'), 12);
  assert.equal(declaredSchema(12), 12);
});

for (const invalid of [undefined, null, '', ' ', '0', '-1', 'abc', '12.5', '12x']) {
  test(`declaredSchema rejects ${JSON.stringify(invalid)}`, () => {
    assert.throws(() => declaredSchema(invalid), error => error.name === 'AssertionError');
  });
}

test('storage schema must equal the declared target and show actual and expected values', () => {
  assert.equal(verifyStorageSchema(12, {storage_schema: 12}), 12);
  assert.throws(
    () => verifyStorageSchema(12, {storage_schema: 13}),
    error => error.name === 'AssertionError' && error.message.includes('actual=13') && error.message.includes('expected=12'),
  );
  assert.throws(
    () => verifyStorageSchema(12, {}),
    error => error.name === 'AssertionError' && error.message.includes('actual=undefined') && error.message.includes('expected=12'),
  );
});
