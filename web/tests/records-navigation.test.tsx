import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import App from '../src/app/App';

// Offline reproduction of the fixed browser journey J07:
// API Keys → row action “历史” → records list scoped to that Key → “下一页”.
// It uses the real shell and the real API client; only HTTP is replaced.

const tenant = { id: 'tenant-alpha', name: 'Journey Alpha', active: true, role: 'administrator' };
const key = {
  id: 'key-primary',
  name: 'Primary journey key',
  application: 'journey',
  hint: 'sk-…abcd',
  models: ['journey-one'],
  enabled: true,
  expires_at: null,
  revision: 3,
  diagnostic_members: [],
};

function requestRow(index: number) {
  return {
    id: `req-${index}`,
    time: '2026-11-01T12:00:00Z',
    alias: 'journey-one',
    key_id: key.id,
    tenant_id: tenant.id,
    state: 'success',
    total_tokens: 7,
    confirmed_input_tokens: 3,
    confirmed_output_tokens: 4,
    fee_micro_usd: '14',
    cost_micro_usd: '4',
    duration_ms: 12,
    pending: 0,
  };
}

type Call = { method: string; url: string; body?: any };

let calls: Call[] = [];

function json(value: unknown): Response {
  return new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } });
}

function handle(url: URL, method: string): Response {
  const path = url.pathname;
  if (path === '/healthz') return json({ version: 'test', storage_schema: 3 });
  if (path === '/admin/api/session') {
    return json({ user: { id: 'user-owner', account: 'owner@example.test', platform: false }, csrf: 'csrf', expires_at: '2099-01-01T00:00:00Z' });
  }
  if (path === '/admin/api/tenants') return json([tenant]);
  if (path === `/admin/api/tenants/${tenant.id}/keys`) return json([key]);
  if (path === `/admin/api/tenants/${tenant.id}/keys/${key.id}/limits`) {
    return json({ limits: { calls: null, rpm: null, tpm: null, concurrency: null, budget_micro_usd: null, hard: false }, usage: { fee_micro_usd: '0', reserved_micro_usd: '0', calls: 0, rpm: 0, tpm: 0, concurrency: 0, pending: 0 } });
  }
  if (path === '/admin/api/workspace/requests') {
    const page = Number(url.searchParams.get('page') ?? '1');
    const pageSize = 20;
    const total = 36;
    const start = (page - 1) * pageSize;
    const count = Math.max(0, Math.min(pageSize, total - start));
    return json({ page, page_size: pageSize, total, items: Array.from({ length: count }, (_, offset) => requestRow(start + offset)) });
  }
  if (path === '/admin/api/workspace/requests/export') {
    return new Response('id,tenant_id\nreq-1,tenant-alpha\n', { status: 200, headers: { 'Content-Type': 'text/csv' } });
  }
  return new Response(JSON.stringify({ error: { code: 'not_found' } }), { status: 404, headers: { 'Content-Type': 'application/json' } });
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
  window.location.hash = '';
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('records navigation from a Key history action', () => {
  it('keeps the Key filter after navigating and shows server page two', async () => {
    render(<App />);
    await screen.findByRole('button', { name: 'API Keys' });

    fireEvent.click(screen.getByRole('button', { name: 'API Keys' }));
    const history = await screen.findByRole('button', { name: '历史' });
    fireEvent.click(history);

    await waitFor(() => expect(document.getElementById('page-title')?.textContent).toBe('调用日志'));
    const keyField = await screen.findByLabelText('Key ID');
    expect((keyField as HTMLInputElement).value).toBe(key.id);

    const next = screen.getByRole('button', { name: '下一页' });
    fireEvent.click(next);
    await screen.findByText(/第2页 ·/);
    expect(calls.some(call => call.url.includes('page=2') && call.url.includes(`key=${key.id}`))).toBe(true);
  });

  it('exports the filtered list through a single management API prefix', async () => {
    // Blob download plumbing is browser-only; the test only needs the URL the
    // client requested and that a blob URL was created for the CSV body.
    const createObjectURL = vi.fn(() => 'blob:export');
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: createObjectURL });
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: () => {} });
    const anchorClick = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});

    render(<App />);
    await screen.findByRole('button', { name: 'API Keys' });
    fireEvent.click(screen.getByRole('button', { name: 'API Keys' }));
    fireEvent.click(await screen.findByRole('button', { name: '历史' }));
    const keyField = await screen.findByLabelText('Key ID');
    expect((keyField as HTMLInputElement).value).toBe(key.id);

    const exportButton = await screen.findByRole('button', { name: '导出筛选' });
    fireEvent.click(exportButton);
    await waitFor(() => expect(calls.some(call => call.url.startsWith('/admin/api/workspace/requests/export?'))).toBe(true));

    const exportCall = calls.find(call => call.url.includes('workspace/requests/export'))!;
    expect(exportCall.url.startsWith('/admin/api/workspace/requests/export?')).toBe(true);
    expect(exportCall.url.includes('/admin/api//admin/api/')).toBe(false);
    expect(exportCall.url.includes(`tenant=${tenant.id}`)).toBe(true);
    await waitFor(() => expect(createObjectURL).toHaveBeenCalledTimes(1));
    anchorClick.mockRestore();
  });
});
