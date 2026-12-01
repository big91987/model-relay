import { describe, expect, it } from 'vitest';
import { scopedPath, tenantPath } from '../src/shared/paths';

describe('shared path builders', () => {
  it('appends the tenant as a query parameter with the correct joiner', () => {
    expect(scopedPath('catalog', 't-1')).toBe('catalog?tenant=t-1');
    expect(scopedPath('workspace/requests/export?a=b', 't 1')).toBe('workspace/requests/export?a=b&tenant=t%201');
    expect(scopedPath('workspace/requests', '中/文')).toBe('workspace/requests?tenant=%E4%B8%AD%2F%E6%96%87');
  });

  it('keeps the bare separator when no tenant is selected (platform scope)', () => {
    expect(scopedPath('catalog', '')).toBe('catalog?');
    expect(scopedPath('catalog?tenant=x', '')).toBe('catalog?tenant=x&');
  });

  it('builds tenant resource paths with encoding', () => {
    expect(tenantPath('limits', 't-1')).toBe('tenants/t-1/limits');
    expect(tenantPath('keys/k-1/limits', 't/1')).toBe('tenants/t%2F1/keys/k-1/limits');
  });
});
