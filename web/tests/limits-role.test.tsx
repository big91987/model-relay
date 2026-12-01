import { render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import App from '../src/app/App';

// A developer sees only the Key limits assigned to them. The tenant-wide limit
// report (and therefore tenant billing facts) must not be requested or shown.
// The server enforces the same boundary; this pins the console half.

const tenant = { id: 'tenant-dev', name: 'Developer Tenant', active: true, role: 'developer' };
const key = {
  id: 'key-assigned',
  name: 'Assigned key',
  application: 'assigned',
  hint: 'sk-…dev1',
  models: ['journey-one'],
  enabled: true,
  expires_at: null,
  revision: 1,
  diagnostic_members: [],
};

const limits = {
  limits: { calls: null, rpm: null, tpm: null, concurrency: null, budget_micro_usd: null, hard: false, revision: 1 },
  usage: { fee_micro_usd: '0', reserved_micro_usd: '0', calls: 2, rpm: 0, tpm: 0, concurrency: 0, pending: 0 },
  period: '2026-11',
  currency: 'USD',
};

type Call = { method: string; url: string };
let calls: Call[] = [];

function json(value: unknown): Response {
  return new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } });
}

function handle(url: URL): Response {
  const path = url.pathname;
  if (path === '/healthz') return json({ version: 'test', storage_schema: 3 });
  if (path === '/admin/api/session') {
    return json({ user: { id: 'user-dev', account: 'dev@example.test', platform: false }, csrf: 'csrf', expires_at: '2099-01-01T00:00:00Z' });
  }
  if (path === '/admin/api/tenants') return json([tenant]);
  if (path === `/admin/api/tenants/${tenant.id}/keys`) return json([key]);
  if (path === `/admin/api/tenants/${tenant.id}/keys/${key.id}/limits`) return json(limits);
  return new Response(JSON.stringify({ error: { code: 'not_found' } }), { status: 404, headers: { 'Content-Type': 'application/json' } });
}

beforeEach(() => {
  calls = [];
  vi.stubGlobal('fetch', vi.fn(async (input: any, init: any = {}) => {
    const raw = typeof input === 'string' ? input : String(input.url ?? input);
    const url = new URL(raw, 'http://localhost');
    calls.push({ method: init.method ?? 'GET', url: url.pathname + url.search });
    return handle(url);
  }));
  window.history.replaceState(null, '', '/admin');
  window.location.hash = `#/limits?tenant=${tenant.id}`;
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('developer limits scope', () => {
  it('shows assigned Key limits without requesting tenant limits', async () => {
    render(<App />);

    await screen.findByText('Assigned key · 独立Key限额');
    expect(screen.getByText('仅显示分配应用的Key限额与使用量；租户账单和整租户用量不可见。')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '调整租户限额' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '调整Key限额' })).not.toBeInTheDocument();

    await waitFor(() => expect(calls.some(call => call.url.startsWith(`/admin/api/tenants/${tenant.id}/keys/${key.id}/limits`))).toBe(true));
    expect(calls.some(call => new URL('http://localhost' + call.url).pathname === `/admin/api/tenants/${tenant.id}/limits`)).toBe(false);
  });
});
