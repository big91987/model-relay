import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import App from '../src/app/App';

// Regression for the billing page route shapes. The server registers bill
// lists and closing under the tenant (`tenants/{tenant}/bills`) but addresses
// an existing bill by id (`bills/{id}`, `bills/{id}/corrections`,
// `bills/{id}/export`). This test drives the real shell and asserts the exact
// URLs the console builds, so a later edit that mixes the two prefixes (or
// double-prefixes `/admin/api/`) fails here instead of 404ing in production.

const tenant = { id: 'tenant-alpha', name: 'Billing Alpha', active: true };
const billRow = {
  period: '2026-09',
  fee_micro_usd: '50',
  cost_micro_usd: '20',
  pending: 0,
  bill_id: 'bill-1',
};
const billDetail = {
  id: 'bill-1',
  tenant_id: tenant.id,
  period: '2026-09',
  original_fee: '50',
  original_cost: '20',
  current_fee_micro_usd: '40',
  adjustment_micro_usd: '-10',
  closed_at: '2026-10-02T00:00:00Z',
  corrections: [],
  currency: 'USD',
  payment: 'not_connected',
};

type Call = { method: string; url: string; body?: any };

let calls: Call[] = [];

function json(value: unknown, status = 200): Response {
  return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
}

function handle(url: URL, method: string): Response {
  const path = url.pathname;
  if (path === '/healthz') return json({ version: 'test', storage_schema: 3 });
  if (path === '/admin/api/session') {
    return json({ user: { id: 'user-platform', account: 'admin@example.test', platform: true }, csrf: 'csrf', expires_at: '2099-01-01T00:00:00Z' });
  }
  if (path === '/admin/api/tenants') return json({ items: [tenant] });
  if (path === '/admin/api/catalog') return json({ items: [] });
  if (path === `/admin/api/tenants/${tenant.id}/bills`) return json({ items: [billRow] });
  if (path === '/admin/api/bills/bill-1') return json(billDetail);
  if (path === '/admin/api/bills/bill-1/export') {
    return new Response('kind,id\nusage,charge-1\n', { status: 200, headers: { 'Content-Type': 'text/csv' } });
  }
  if (path === '/admin/api/bills/bill-1/corrections' && method === 'POST') {
    return json({ id: 'correction-1', original_fee: '50', adjustment: '-10', adjustment_period: '2026-11' }, 201);
  }
  return json({ error: { code: 'not_found' } }, 404);
}

beforeEach(() => {
  calls = [];
  vi.stubGlobal('fetch', vi.fn(async (input: any, init: any = {}) => {
    const raw = typeof input === 'string' ? input : String(input.url ?? input);
    const url = new URL(raw, 'http://localhost');
    const method = init.method ?? 'GET';
    calls.push({ method, url: url.pathname + url.search, body: init.body });
    return handle(url, method);
  }));
  window.history.replaceState(null, '', '/admin');
  window.location.hash = `#/billing?tenant=${tenant.id}`;
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('billing bill route shapes', () => {
  it('loads the tenant list, then addresses detail/correction/export by bill id', async () => {
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: vi.fn(() => 'blob:bill-export') });
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: () => {} });
    const anchorClick = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});

    render(<App />);

    // List is tenant-scoped.
    await waitFor(() => expect(calls.some(call => call.url.startsWith(`/admin/api/tenants/${tenant.id}/bills?`))).toBe(true));

    fireEvent.click(await screen.findByRole('button', { name: '详情 / 更正' }));
    await screen.findByRole('button', { name: '导出周期完整账单' });

    // Detail is addressed by id, never by the tenant list path.
    expect(calls.some(call => call.url === '/admin/api/bills/bill-1')).toBe(true);
    expect(calls.some(call => call.url.includes(`/tenants/${tenant.id}/bills/bill-1`))).toBe(false);

    // Export keeps the single management API prefix and the bill id path.
    fireEvent.click(screen.getByRole('button', { name: '导出周期完整账单' }));
    await waitFor(() => expect(calls.some(call => call.url.startsWith('/admin/api/bills/bill-1/export?'))).toBe(true));
    const exportCall = calls.find(call => call.url.includes('/bills/bill-1/export'))!;
    expect(exportCall.url.includes('/admin/api//admin/api/')).toBe(false);
    expect(exportCall.url.includes(`tenant=${tenant.id}`)).toBe(true);

    // Correction posts to the same bill-id route, not the tenant list route.
    fireEvent.click(screen.getByRole('button', { name: '追加更正' }));
    const amount = (await screen.findByLabelText('有符号更正金额（微美元）')) as HTMLInputElement;
    const reason = screen.getByLabelText('原因') as HTMLInputElement;
    amount.value = '-10';
    reason.value = 'controlled correction';
    fireEvent.click(screen.getByRole('button', { name: '保存' }));

    await waitFor(() => expect(calls.some(call => call.method === 'POST' && call.url === '/admin/api/bills/bill-1/corrections')).toBe(true));
    const correction = calls.find(call => call.method === 'POST' && call.url.includes('/bills/bill-1/corrections'))!;
    expect(JSON.parse(correction.body).amount_micro_usd).toBe(-10);
    expect(correction.url.includes(`/tenants/${tenant.id}/bills/bill-1`)).toBe(false);

    anchorClick.mockRestore();
  });
});
