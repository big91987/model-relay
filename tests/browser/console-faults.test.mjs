import assert from 'node:assert/strict';
import {test} from 'node:test';
import {assertRotationLimitsUnchanged} from './console-faults.mjs';

// The rotation case compares two full limits payloads taken seconds apart. Only
// usage.rpm/usage.tpm are scoped to the current wall-clock minute, so those two
// counters may reset when the recovery crosses a minute boundary; everything
// else must remain byte-identical. The section performs no gateway call, so the
// next window must start at exactly zero: a residual 1 is newly added metering,
// not a rollover, and must not be hidden by a non-increasing comparison.
const payload = overrides => ({
  budget_remaining_micro_usd: null,
  currency: 'USD',
  limits: {calls: null, rpm: null, tpm: null, concurrency: null, budget_micro_usd: null, hard: false, revision: 1},
  period: '2026-12',
  platform_limits: null,
  soft_budget_exceeded: false,
  unknown_carry: true,
  usage: {calls: 5, rpm: 5, tpm: 21, concurrency: 0, fee_micro_usd: '0', reserved_micro_usd: '0', pending: 0},
  ...overrides
});
const snapshot = (minute, overrides) => ({minute, value: payload(overrides)});

test('identical payloads within one minute must match exactly',()=>{
  const receipt = assertRotationLimitsUnchanged(snapshot(100), snapshot(100));
  assert.deepEqual(receipt, {mode: 'exact', minute_before: 100, minute_after: 100});
});

test('any drift within one minute is rejected, including minute counters',()=>{
  assert.throws(()=>assertRotationLimitsUnchanged(snapshot(100), snapshot(100, {usage: {...payload().usage, rpm: 4}})), /rpm/);
  assert.throws(()=>assertRotationLimitsUnchanged(snapshot(100), snapshot(100, {limits: {...payload().limits, revision: 2}})));
});

test('a crossed minute boundary tolerates only the rpm/tpm reset',()=>{
  const before = snapshot(100);
  const after = snapshot(101, {usage: {...payload().usage, rpm: 0, tpm: 0}});
  const receipt = assertRotationLimitsUnchanged(before, after);
  assert.deepEqual(receipt, {mode: 'minute_reset', minute_before: 100, minute_after: 101, before_rpm: 5, after_rpm: 0, before_tpm: 21, after_tpm: 0});
});

test('a crossed boundary still rejects period-scoped or limit drift',()=>{
  const after = overrides => snapshot(101, {usage: {...payload().usage, rpm: 0, tpm: 0}, ...overrides});
  assert.throws(()=>assertRotationLimitsUnchanged(snapshot(100), after({usage: {...payload().usage, rpm: 0, tpm: 0, calls: 6}})));
  assert.throws(()=>assertRotationLimitsUnchanged(snapshot(100), after({limits: {...payload().limits, budget_micro_usd: 10}})));
  assert.throws(()=>assertRotationLimitsUnchanged(snapshot(100), after({period: '2027-01'})));
});

test('a crossed boundary rejects any nonzero new-window metering, even below the old count',()=>{
  // 5 -> 1 is the dangerous case: a non-increasing tolerance would accept it,
  // but the recovery made no gateway call, so the next window must be zero.
  assert.throws(()=>assertRotationLimitsUnchanged(snapshot(100), snapshot(101, {usage: {...payload().usage, rpm: 1, tpm: 0}})), /rotation added 1 requests/);
  assert.throws(()=>assertRotationLimitsUnchanged(snapshot(100), snapshot(101, {usage: {...payload().usage, rpm: 0, tpm: 1}})), /rotation added 1 tokens/);
  assert.throws(()=>assertRotationLimitsUnchanged(snapshot(100), snapshot(101, {usage: {...payload().usage, rpm: 6, tpm: 21}})), /rotation added 6 requests/);
});
