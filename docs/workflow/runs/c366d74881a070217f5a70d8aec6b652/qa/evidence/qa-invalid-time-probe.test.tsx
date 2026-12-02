import { fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderApp } from './app-harness';

// Independent QA probe for AC-2's invalid-time branch. It was executed once
// from web/tests/ in the QA session (copied there as qa-invalid-time-tmp.test.tsx
// so the project include pattern picked it up), then removed; the product/test
// source fingerprint was re-checked against the fixed-test receipt afterwards.
// This archived copy keeps the import as executed. It records what the
// candidate actually does: the readable error and absence of stale rows are
// correct, but the filter form disappears, so the user cannot correct the
// invalid value and only the retry of the same invalid query is offered.

const tenant = { id: 'tenant-alpha', name: 'Journey Alpha', active: true, role: 'administrator' };
const key = {
  id: 'key-primary', name: 'Primary journey key', application: 'journey', hint: 'sk-…abcd',
  models: ['journey-one'], enabled: true, expires_at: null, revision: 3, diagnostic_members: [],
};
const plainID = 'req-plain-abcdef0123456789';
let calls: string[] = [];

function json(value: unknown, status = 200): Response {
  return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
}

function records(url: URL): Response {
  if (url.searchParams.get('from') === 'not-a-time') {
    return json({ error: { code: 'invalid_time_filter' } }, 400);
  }
  const wanted = url.searchParams.get('request_id');
  const items = wanted === plainID ? [{
    id: plainID, time: '2026-11-01T12:00:00Z', alias: 'journey-one', key_id: key.id,
    tenant_id: tenant.id, state: 'success', total_tokens: 7, confirmed_input_tokens: 3,
    confirmed_output_tokens: 4, fee_micro_usd: '14', cost_micro_usd: '4', duration_ms: 12, pending: 0,
  }] : [];
  return json({ page: 1, page_size: 25, total: items.length, items });
}

function handle(url: URL): Response {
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
  if (path === '/admin/api/workspace/requests') return records(url);
  return json({ error: { code: 'not_found' } }, 404);
}

beforeEach(() => {
  calls = [];
  vi.stubGlobal('fetch', vi.fn(async (input: any) => {
    const raw = typeof input === 'string' ? input : String(input.url ?? input);
    const url = new URL(raw, 'http://localhost');
    calls.push(url.pathname + url.search);
    return handle(url);
  }));
  window.history.replaceState(null, '', '/admin');
  window.location.hash = '';
});

afterEach(() => vi.unstubAllGlobals());

describe('QA invalid time filter branch', () => {
  it('shows the readable error and no stale rows, but hides the filter form', async () => {
    renderApp();
    await screen.findByRole('button', { name: '调用日志' });
    fireEvent.click(screen.getByRole('button', { name: '调用日志' }));
    await screen.findByLabelText('Request ID');

    fireEvent.change(screen.getByLabelText('Request ID'), { target: { value: plainID } });
    fireEvent.change(screen.getByLabelText('起始UTC时间'), { target: { value: 'not-a-time' } });
    fireEvent.click(screen.getByRole('button', { name: '筛选' }));

    await screen.findByText(/读取失败：时间筛选无效/);
    expect(screen.queryByText(plainID)).toBeNull();
    expect(document.querySelector('#content tbody')).toBeNull();
    expect(screen.getByRole('button', { name: '重试读取' })).toBeInTheDocument();

    // AC-2 recovery clause: the user should be able to correct the value.
    // Current behavior removes the whole filter form, so the only in-place
    // action is retrying the same invalid query.
    expect(screen.queryByLabelText('起始UTC时间')).toBeNull();
    expect(screen.queryByLabelText('Request ID')).toBeNull();
    expect(screen.queryByRole('button', { name: '筛选' })).toBeNull();
    const readsBefore = calls.filter(value => value.includes('from=not-a-time')).length;
    fireEvent.click(screen.getByRole('button', { name: '重试读取' }));
    await waitFor(() => expect(calls.filter(value => value.includes('from=not-a-time')).length).toBe(readsBefore + 1));
    await screen.findByText(/读取失败：时间筛选无效/);
  });
});
