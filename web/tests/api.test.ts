import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiClient } from '../src/shared/api';

function client(overrides: Partial<{ epoch: () => number; user: () => string | undefined; unauthorized: () => void }> = {}) {
  const state = { epoch: 0, user: 'user-1', unauthorized: 0 };
  const api = new ApiClient({
    epoch: overrides.epoch ?? (() => state.epoch),
    user: overrides.user ?? (() => state.user),
    csrf: () => 'csrf-token',
    onUnauthorized: () => {
      state.unauthorized++;
      overrides.unauthorized?.();
    },
    onForbidden: () => {},
  });
  return { api, state };
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('ApiClient', () => {
  it('sends CSRF, idempotency and same-origin credentials', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response('{"ok":true}', { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const { api } = client();
    await api.request('tenants', 'POST', { name: 'x' }, 'operation-1');
    const [path, init] = fetchMock.mock.calls[0];
    expect(path).toBe('/admin/api/tenants');
    expect(init.credentials).toBe('same-origin');
    expect(init.headers['X-CSRF-Token']).toBe('csrf-token');
    expect(init.headers['Idempotency-Key']).toBe('operation-1');
  });

  it('turns a selected key identifier into the declared protocol header', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response('{"ok":true}', { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const { api } = client();
    await api.request('speech/syntheses?tenant=t1', 'POST', { text: 'x' }, 'operation-1', { keyID: 'key-1' });
    const [, init] = fetchMock.mock.calls[0];
    expect(init.headers['X-Console-Key-ID']).toBe('key-1');
    expect(init.headers['X-CSRF-Token']).toBe('csrf-token');
  });

  it('builds same-origin management asset URLs through the shared path owner', () => {
    const { api } = client();
    expect(api.url('speech/syntheses/req-1/audio?tenant=t1')).toBe('/admin/api/speech/syntheses/req-1/audio?tenant=t1');
  });

  it('maps server error codes and signs out on 401', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('{"error":{"code":"unauthorized"}}', { status: 401 })));
    const { api, state } = client();
    await expect(api.request('session')).rejects.toMatchObject({ code: 'unauthorized', status: 401, message: '未登录或会话已失效' });
    expect(state.unauthorized).toBe(1);
  });

  it('does not sign out when a login attempt itself is rejected', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('{"error":{"code":"unauthorized"}}', { status: 401 })));
    const { api, state } = client();
    await expect(api.request('login', 'POST', {})).rejects.toBeTruthy();
    expect(state.unauthorized).toBe(0);
  });

  it('opens gateway streams through the shared transport with same-origin credentials', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response('data: [DONE]', { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const { api } = client();
    const response = await api.stream('/v1/chat/completions', {
      method: 'POST',
      headers: { Authorization: 'Bearer session-key' },
      body: '{}',
    });
    expect(response.status).toBe(200);
    const [path, init] = fetchMock.mock.calls[0];
    expect(path).toBe('/v1/chat/completions');
    expect(init.credentials).toBe('same-origin');
    expect(init.headers.Authorization).toBe('Bearer session-key');
  });

  it('discards a stream response after the scope epoch changed', async () => {
    let release: (value: Response) => void = () => {};
    vi.stubGlobal('fetch', vi.fn().mockImplementation(() => new Promise<Response>(resolve => { release = resolve; })));
    const { api, state } = client();
    const pending = api.stream('/v1/chat/completions', { method: 'POST' });
    state.epoch++;
    release(new Response('data: [DONE]', { status: 200 }));
    await expect(pending).rejects.toMatchObject({ name: 'StaleScopeError' });
  });

  it('discards a late response after the scope epoch changed', async () => {
    let release: (value: Response) => void = () => {};
    vi.stubGlobal('fetch', vi.fn().mockImplementation(() => new Promise<Response>(resolve => { release = resolve; })));
    const { api, state } = client();
    const pending = api.request('session');
    state.epoch++;
    release(new Response('{"csrf":"old"}', { status: 200 }));
    await expect(pending).rejects.toMatchObject({ name: 'StaleScopeError' });
  });
});
