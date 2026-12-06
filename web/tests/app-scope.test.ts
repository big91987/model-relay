import { describe, expect, it } from 'vitest';
import { initialScope, scopeReducer, settleReadback, type ScopeState } from '../src/app/scope';

const session = { user: { id: 'u1', account: 'owner', platform: false }, csrf: 'csrf', expires_at: '2099-01-01T00:00:00Z' };

function signedIn(): ScopeState {
  let state = initialScope('overview');
  state = scopeReducer(state, { type: 'sessionSet', session });
  state = scopeReducer(state, { type: 'signedIn' });
  state = scopeReducer(state, { type: 'tenantsSynced', tenants: [{ id: 't1', name: 'One', active: true }, { id: 't2', name: 'Two', active: true }], tenant: 't1' });
  return state;
}

describe('console scope transitions', () => {
  it('selects a tenant as one transition and drops list state', () => {
    const state = signedIn();
    const filtered = scopeReducer(state, { type: 'filtersSet', filters: { key: 'k1' } });
    const paged = scopeReducer(filtered, { type: 'pageNumberSet', pageNumber: 3 });
    const changed = scopeReducer(paged, { type: 'tenantSelected', tenant: 't2', page: 'records' });
    expect(changed.tenant).toBe('t2');
    expect(changed.page).toBe('records');
    expect(changed.filters).toEqual({});
    expect(changed.pageNumber).toBe(1);
    expect(changed.revision).toBe(paged.revision + 1);
  });

  it('keeps filters on a same-tenant page change but clears them across tenants', () => {
    const state = scopeReducer(signedIn(), { type: 'filtersSet', filters: { key: 'k1' } });
    const sameTenant = scopeReducer(state, { type: 'routeChanged', page: 'records', tenant: 't1' });
    expect(sameTenant.filters).toEqual({ key: 'k1' });
    expect(sameTenant.pageNumber).toBe(1);
    const crossTenant = scopeReducer(state, { type: 'routeChanged', page: 'records', tenant: 't2' });
    expect(crossTenant.filters).toEqual({});
  });

  it('signs out by clearing session, tenants and pending readback', () => {
    const state = signedIn();
    const out = scopeReducer(state, { type: 'signedOut' });
    expect(out.boot).toBe('signedOut');
    expect(out.session).toBeNull();
    expect(out.tenants).toEqual([]);
    expect(out.tenant).toBe('');
    expect(out.filters).toEqual({});
    expect(out.readback.pending).toBe(false);
    expect(out.revision).toBe(state.revision + 1);
  });

  it('binds a readback to the revision it started at and ignores a stale settle', () => {
    const state = scopeReducer(signedIn(), { type: 'readbackBegin', token: 4 });
    expect(state.readback.pending).toBe(true);
    expect(state.readback.targetRevision).toBe(state.revision);
    const nextRevision = state.revision + 1;
    // An old page's completion carries the previous revision and is dropped.
    expect(settleReadback(state.readback, state.revision - 1, true).pending).toBe(true);
    const settled = settleReadback(state.readback, state.revision, true);
    expect(settled.pending).toBe(false);
    // A different token cannot end the newer readback.
    const newer = scopeReducer(state, { type: 'readbackBegin', token: 5 });
    const stale = scopeReducer(newer, { type: 'readbackEnd', token: 4, error: null });
    expect(stale.readback.token).toBe(5);
    expect(stale.readback.pending).toBe(true);
    expect(nextRevision).toBeGreaterThan(state.revision);
  });

  it('retargets a pending readback to the revision the reloaded page renders', () => {
    const pending = scopeReducer(signedIn(), { type: 'readbackBegin', token: 9 });
    const reloaded = scopeReducer(pending, { type: 'reload' });
    expect(reloaded.revision).toBe(pending.revision + 1);
    expect(reloaded.readback.targetRevision).toBe(reloaded.revision);
  });

  it('invalidates the readback on navigation so a late response cannot mark it done', () => {
    const pending = scopeReducer(signedIn(), { type: 'readbackBegin', token: 7 });
    const navigated = scopeReducer(pending, { type: 'routeChanged', page: 'records', tenant: null });
    expect(navigated.readback.pending).toBe(false);
    expect(navigated.readback.token).toBeGreaterThan(pending.readback.token);
  });
});
