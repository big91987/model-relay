import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderApp } from './app-harness';

// In-flight (concurrency) limits are their own dimension: an unset cap reads
// "不限" (not "无限"), the summary appends "在途请求上限 N / 当前在途 M", the
// editor keeps the exact in-flight wording and submits an explicit null when
// cleared, and the Key list exposes "current / cap" per Key. A missing field
// must never pass as unlimited by accident.

const tenant = { id: 'tenant-concurrency', name: 'Concurrency Tenant', active: true, role: 'administrator' };

const keys = [
  { id: 'key-capped', name: 'Capped', application: 'app', hint: 'mr_capped', models: ['chat-a'], enabled: true, expires_at: null, revision: 1, diagnostic_members: [] },
  { id: 'key-open', name: 'Uncapped', application: 'app', hint: 'mr_open', models: ['chat-a'], enabled: true, expires_at: null, revision: 1, diagnostic_members: [] },
];
const keyCaps: Record<string, number | null> = { 'key-capped': 2, 'key-open': null };
let writes: Array<{ method: string; path: string; body: any }> = [];

function report(concurrency?: number | null) {
  const limits: Record<string, unknown> = { calls: null, rpm: null, tpm: null, budget_micro_usd: null, hard: false, revision: 1 };
  // An absent field is distinct from an explicit null: only null is "不限".
  if (concurrency !== undefined) limits.concurrency = concurrency;
  return {
    limits,
    usage: { fee_micro_usd: '0', reserved_micro_usd: '0', calls: 0, rpm: 0, tpm: 0, concurrency: 0, pending: 0 },
    period: '2026-11',
    currency: 'USD',
  };
}

function json(value: unknown, status = 200): Response {
  return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
}

const keyLimitPath = /^\/admin\/api\/tenants\/tenant-concurrency\/keys\/([^/]+)\/limits$/;

function handle(url: URL): Response {
  const path = url.pathname;
  if (path === '/healthz') return json({ version: 'test', storage_schema: 3 });
  if (path === '/admin/api/session') {
    return json({ user: { id: 'user-owner', account: 'owner@example.test', platform: false }, csrf: 'csrf', expires_at: '2099-01-01T00:00:00Z' });
  }
  if (path === '/admin/api/tenants') return json([tenant]);
  if (path === `/admin/api/tenants/${tenant.id}/keys`) return json(keys);
  if (path === `/admin/api/tenants/${tenant.id}/limits`) return json(report(null));
  const match = keyLimitPath.exec(path);
  if (match) return json(report(keyCaps[match[1]]));
  return json({ error: { code: 'not_found' } }, 404);
}

beforeEach(() => {
  writes = [];
  keyCaps['key-capped'] = 2;
  keyCaps['key-open'] = null;
  vi.stubGlobal('fetch', vi.fn(async (input: any, init: any = {}) => {
    const raw = typeof input === 'string' ? input : String(input.url ?? input);
    const url = new URL(raw, 'http://localhost');
    const method = init.method ?? 'GET';
    if (method === 'PUT') {
      const match = keyLimitPath.exec(url.pathname);
      if (match) {
        const body = JSON.parse(String(init.body ?? '{}'));
        writes.push({ method, path: url.pathname, body });
        keyCaps[match[1]] = body.concurrency;
        return json(report(body.concurrency));
      }
    }
    return handle(url);
  }));
  window.history.replaceState(null, '', '/admin');
  window.location.hash = `#/limits?tenant=${tenant.id}`;
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('in-flight limit presentation', () => {
  it('renders the in-flight cap and current count, with 不限 only for an unset cap', async () => {
    renderApp();
    await screen.findByText('Capped · 独立Key限额');

    // Tenant summary plus the uncapped Key card both read "不限"; the capped
    // Key card is distinct.
    expect(screen.getAllByText(/在途请求上限 不限 \/ 当前在途 0/).length).toBe(2);
    const cappedCard = screen.getByText('Capped · 独立Key限额').closest('.card') as HTMLElement;
    expect(within(cappedCard).getByText(/在途请求上限 2 \/ 当前在途 0/)).toBeTruthy();
    // One row per summary (tenant + two Keys), named for the in-flight count.
    expect(screen.getAllByText('当前在途请求').length).toBe(3);
    const openCard = screen.getByText('Uncapped · 独立Key限额').closest('.card') as HTMLElement;
    expect(within(openCard).getAllByText('不限').length).toBeGreaterThan(0);
  });

  it('a missing cap in the summary renders 未知, never 不限', async () => {
    delete (keyCaps as Record<string, number | null | undefined>)['key-open'];
    renderApp();
    await screen.findByText('Capped · 独立Key限额');
    const openCard = screen.getByText('Uncapped · 独立Key限额').closest('.card') as HTMLElement;
    expect(within(openCard).getByText(/在途请求上限 未知 \/ 当前在途 0/)).toBeTruthy();
    expect(within(openCard).queryByText(/在途请求上限 不限/)).toBeNull();
  });

  it('labels the editor 在途请求上限 with dedicated help and submits an explicit null when cleared', async () => {
    renderApp();
    await screen.findByText('Capped · 独立Key限额');
    const card = screen.getByText('Capped · 独立Key限额').closest('.card') as HTMLElement;
    fireEvent.click(within(card).getByRole('button', { name: '调整Key限额' }));
    const input = (await screen.findByLabelText('在途请求上限')) as HTMLInputElement;
    expect(input.value).toBe('2');
    expect(screen.getByText('留空为不限；0 表示拒绝所有新请求；正整数为同时受理上限。调整只影响后续受理，不清零已用量。')).toBeTruthy();
    expect(screen.queryByLabelText('本地并发')).toBeNull();

    fireEvent.change(input, { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: '保存' }));
    await waitFor(() => expect(writes.some(write => write.method === 'PUT' && write.path.endsWith('/key-capped/limits') && write.body.concurrency === null)).toBe(true));
    // The write carries the dimension explicitly; it is not omitted.
    expect(Object.prototype.hasOwnProperty.call(writes.find(write => write.path.endsWith('/key-capped/limits'))?.body ?? {}, 'concurrency')).toBe(true);
  });
});

describe('Key list in-flight column', () => {
  it('shows current / cap per Key and 不限 for an unset cap', async () => {
    window.location.hash = `#/keys?tenant=${tenant.id}`;
    renderApp();
    await screen.findByText('在途请求（当前 / 上限）');
    const cappedRow = screen.getByText('Capped').closest('tr') as HTMLElement;
    expect(within(cappedRow).getByText('0 / 2')).toBeTruthy();
    const openRow = screen.getByText('Uncapped').closest('tr') as HTMLElement;
    expect(within(openRow).getByText('0 / 不限')).toBeTruthy();
  });

  it('a missing cap field renders 未知, never 不限', async () => {
    // Simulate a partially loaded/older payload that drops the dimension.
    delete (keyCaps as Record<string, number | null | undefined>)['key-open'];
    window.location.hash = `#/keys?tenant=${tenant.id}`;
    renderApp();
    await screen.findByText('在途请求（当前 / 上限）');
    const openRow = screen.getByText('Uncapped').closest('tr') as HTMLElement;
    expect(within(openRow).getByText('0 / 未知')).toBeTruthy();
    expect(within(openRow).queryByText('0 / 不限')).toBeNull();
  });
});
