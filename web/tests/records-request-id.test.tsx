import { fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderApp } from './app-harness';

// Offline reproduction of the exact Request ID query contract on the records
// page: pasted whitespace is trimmed before querying, a zero result explains
// itself (per active filters) and never shows stale rows, a new filter resets
// the page to 1, and export/retry keep carrying the active filters.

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
const plainID = 'req-plain-abcdef0123456789';

function requestRow(index: number) {
  return {
    id: index === 0 ? plainID : `req-${index}`,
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
// Each scenario installs its own records endpoint before rendering the app.
let records: (url: URL) => Response = () =>
  new Response(JSON.stringify({ error: { code: 'not_found' } }), { status: 404 });

function json(value: unknown, status = 200): Response {
  return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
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
  if (path === '/admin/api/workspace/requests') return records(url);
  if (path === '/admin/api/workspace/requests/export') {
    return new Response('id,tenant_id\nreq-1,tenant-alpha\n', { status: 200, headers: { 'Content-Type': 'text/csv' } });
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
  window.location.hash = '';
});

afterEach(() => {
  vi.unstubAllGlobals();
});

function recordQueries(): URLSearchParams[] {
  return calls
    .filter(call => call.url.startsWith('/admin/api/workspace/requests?'))
    .map(call => new URL('http://localhost' + call.url).searchParams);
}

async function openRecords() {
  renderApp();
  await screen.findByRole('button', { name: '调用日志' });
  fireEvent.click(screen.getByRole('button', { name: '调用日志' }));
  await waitFor(() => expect(document.getElementById('page-title')?.textContent).toBe('调用日志'));
  await screen.findByLabelText('Request ID');
}

function submitFilter(values: Record<string, string>) {
  for (const [label, value] of Object.entries(values)) {
    fireEvent.change(screen.getByLabelText(label), { target: { value } });
  }
  fireEvent.click(screen.getByRole('button', { name: '筛选' }));
}

describe('records exact Request ID query', () => {
  it('trims pasted whitespace off the Request ID before querying and shows the trimmed filter', async () => {
    records = () => json({ page: 1, page_size: 25, total: 1, items: [requestRow(0)] });
    await openRecords();
    submitFilter({ 'Request ID': ` ${plainID} ` });
    await waitFor(() => {
      const latest = recordQueries()[recordQueries().length - 1];
      expect(latest?.get('request_id')).toBe(plainID);
    });
    // After the submit the applied filter and the input content agree, so a
    // second submit does not silently change the query.
    expect(((await screen.findByLabelText('Request ID')) as HTMLInputElement).value).toBe(plainID);
    const hits = recordQueries().filter(params => params.get('request_id') === plainID);
    expect(hits.every(params => params.get('page') === '1')).toBe(true);
  });

  it('sends a whitespace-only Request ID as not filled in', async () => {
    records = url => {
      const wanted = url.searchParams.get('request_id');
      const total = wanted ? 0 : 2;
      return json({ page: Number(url.searchParams.get('page') ?? 1), page_size: 25, total, items: [] });
    };
    await openRecords();
    submitFilter({ 'Request ID': '   ' });
    await waitFor(() => {
      const latest = recordQueries()[recordQueries().length - 1];
      expect(latest?.get('request_id')).toBe('');
    });
    await screen.findByText('当前范围暂无数据');
  });

  it('explains a Request ID miss with its own empty state and no stale rows', async () => {
    records = url => {
      const wanted = url.searchParams.get('request_id');
      return wanted
        ? json({ page: 1, page_size: 25, total: 0, items: [] })
        : json({ page: 1, page_size: 25, total: 1, items: [requestRow(0)] });
    };
    await openRecords();
    expect(await screen.findByText(plainID)).toBeInTheDocument();
    submitFilter({ 'Request ID': 'missing-request-id' });
    await screen.findByText('未找到该 Request ID 对应的请求，请确认 ID 完整无误');
    expect(screen.queryByText('当前范围暂无数据')).toBeNull();
    expect(document.querySelector('#content tbody')).toBeNull();
    expect(screen.queryByText(plainID)).toBeNull();
  });

  it('uses the generic filtered empty state when more than the Request ID is active', async () => {
    records = url => {
      const wanted = url.searchParams.get('request_id');
      return wanted
        ? json({ page: 1, page_size: 25, total: 0, items: [] })
        : json({ page: 1, page_size: 25, total: 1, items: [requestRow(0)] });
    };
    await openRecords();
    submitFilter({ 'Request ID': 'missing-request-id', 终态: 'success' });
    await screen.findByText('当前筛选条件下无匹配请求，请调整或清空筛选后重试');
    expect(screen.queryByText('未找到该 Request ID 对应的请求，请确认 ID 完整无误')).toBeNull();
    expect(screen.queryByText('当前范围暂无数据')).toBeNull();
  });

  it('keeps the default empty copy for an unfiltered empty scope', async () => {
    records = () => json({ page: 1, page_size: 25, total: 0, items: [] });
    await openRecords();
    await screen.findByText('当前范围暂无数据');
    expect(screen.queryByText('未找到该 Request ID 对应的请求，请确认 ID 完整无误')).toBeNull();
    expect(screen.queryByText('当前筛选条件下无匹配请求，请调整或清空筛选后重试')).toBeNull();
  });

  it('resets to page 1 when a new filter is submitted and reports the filtered total', async () => {
    records = url => {
      const wanted = url.searchParams.get('request_id');
      const page = Number(url.searchParams.get('page') ?? '1');
      if (wanted) return json({ page, page_size: 25, total: 0, items: [] });
      const pageSize = 20;
      const total = 36;
      const start = (page - 1) * pageSize;
      const count = Math.max(0, Math.min(pageSize, total - start));
      return json({ page, page_size: pageSize, total, items: Array.from({ length: count }, (_, offset) => requestRow(start + offset)) });
    };
    await openRecords();
    fireEvent.click(screen.getByRole('button', { name: '下一页' }));
    await screen.findByText(/第2页 ·/);
    submitFilter({ 'Request ID': plainID });
    await waitFor(() => {
      const hits = recordQueries().filter(params => params.get('request_id') === plainID);
      expect(hits.length).toBeGreaterThan(0);
      expect(hits.every(params => params.get('page') === '1')).toBe(true);
    });
    await screen.findByText('第1页 · 0条');
    expect(screen.queryByText(/第2页 ·/)).toBeNull();
  });

  it('keeps the active Request ID filter on the CSV export', async () => {
    const createObjectURL = vi.fn(() => 'blob:export');
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: createObjectURL });
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: () => {} });
    const anchorClick = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    records = url => {
      const wanted = url.searchParams.get('request_id');
      return wanted
        ? json({ page: 1, page_size: 25, total: 0, items: [] })
        : json({ page: 1, page_size: 25, total: 1, items: [requestRow(0)] });
    };
    await openRecords();
    submitFilter({ 'Request ID': plainID });
    await screen.findByText('未找到该 Request ID 对应的请求，请确认 ID 完整无误');
    fireEvent.click(await screen.findByRole('button', { name: '导出筛选' }));
    await waitFor(() => expect(calls.some(call => call.url.startsWith('/admin/api/workspace/requests/export?'))).toBe(true));
    const exportCall = calls.find(call => call.url.includes('workspace/requests/export'))!;
    expect(new URL('http://localhost' + exportCall.url).searchParams.get('request_id')).toBe(plainID);
    await waitFor(() => expect(createObjectURL).toHaveBeenCalledTimes(1));
    anchorClick.mockRestore();
  });

  it('keeps the filter form editable after an invalid time read fails, so a corrected value recovers', async () => {
    records = url => {
      if (url.searchParams.get('from') === 'not-a-time') {
        return json({ error: { code: 'invalid_time_filter' } }, 400);
      }
      const wanted = url.searchParams.get('request_id');
      return wanted
        ? json({ page: 1, page_size: 25, total: 1, items: [requestRow(0)] })
        : json({ page: 1, page_size: 25, total: 2, items: [requestRow(0), requestRow(1)] });
    };
    await openRecords();
    // Seed a visible row so the failure proves stale data is withheld.
    expect(await screen.findByText(plainID)).toBeInTheDocument();

    submitFilter({ 'Request ID': plainID, '起始UTC时间': 'not-a-time' });
    await screen.findByText(/读取失败：时间筛选无效/);
    expect(screen.queryByText(plainID)).toBeNull();
    expect(document.querySelector('#content tbody')).toBeNull();

    // AC-2 recovery clause: the readable error must not replace the form, and
    // the rejected value stays editable instead of forcing a blind retry.
    const from = (await screen.findByLabelText('起始UTC时间')) as HTMLInputElement;
    expect(from.value).toBe('not-a-time');
    expect(screen.getByLabelText('Request ID')).toBeTruthy();
    expect(screen.getByRole('button', { name: '筛选' })).toBeTruthy();

    fireEvent.change(from, { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: '筛选' }));
    await screen.findByText(plainID);
    expect(screen.queryByText(/读取失败：/)).toBeNull();
    const latest = recordQueries()[recordQueries().length - 1];
    expect(latest?.get('request_id')).toBe(plainID);
    expect(latest?.get('from')).toBe('');
  });

  it('keeps the read-failure retry working with filters applied', async () => {
    let failures = 0;
    records = url => {
      if (url.searchParams.get('request_id') === plainID && failures === 0) {
        failures += 1;
        return json({ error: { code: 'storage_unavailable' } }, 503);
      }
      return json({ page: 1, page_size: 25, total: 1, items: [requestRow(0)] });
    };
    await openRecords();
    submitFilter({ 'Request ID': plainID });
    await screen.findByText(/读取失败：/);
    fireEvent.click(screen.getByRole('button', { name: '重试读取' }));
    await screen.findByText(plainID);
    expect(screen.queryByText(/读取失败：/)).toBeNull();
    expect(failures).toBe(1);
  });
});
