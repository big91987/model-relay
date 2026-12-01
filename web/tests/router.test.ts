import { describe, expect, it } from 'vitest';
import { bootRoute, hashFor, parseHash } from '../src/shared/router';

describe('hash routing', () => {
  it('parses pages and tenant scope', () => {
    expect(parseHash('#/records?tenant=a%20b')).toEqual({ page: 'records', tenant: 'a b', valid: true });
  });
  it('falls back to overview for empty or unknown routes', () => {
    expect(parseHash('')).toEqual({ page: 'overview', tenant: '', valid: false });
    expect(parseHash('#/nope')).toEqual({ page: 'overview', tenant: '', valid: false });
  });
  it('does not treat an invitation fragment as a route', () => {
    expect(parseHash('#invitation-token').valid).toBe(false);
  });
  it('builds hashes without leaking an empty tenant', () => {
    expect(hashFor('keys', '')).toBe('#/keys');
    expect(hashFor('keys', 'tenant-1')).toBe('#/keys?tenant=tenant-1');
  });
  it('restores ordinary pages after a reload', () => {
    expect(bootRoute(parseHash('#/records?tenant=t1'))).toEqual({ page: 'records', tenant: 't1', valid: true });
  });
  it('never restores the call-test page from a full document load', () => {
    expect(bootRoute(parseHash('#/playground?tenant=t1'))).toEqual({ page: 'overview', tenant: 't1', valid: true });
    expect(bootRoute(parseHash('#/playground'))).toEqual({ page: 'overview', tenant: '', valid: true });
    expect(bootRoute(parseHash(''))).toEqual({ page: 'overview', tenant: '', valid: false });
  });
});
