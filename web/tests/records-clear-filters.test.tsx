import { fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderApp } from './app-harness';

// Offline reproduction of the records page "清除筛选" action: applied query
// conditions (manual or programmatic) can be cleared in one click, restoring
// the unfiltered current-tenant first page, including after zero results and
// invalid-time errors. It is never offered without applied conditions, and the
// shared filter form keeps the usage page unchanged.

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
const filterFields = ['model', 'key', 'state', 'request_id', 'from', 'to'];

function requestRow(index: number) {
  return {
    id: index === 0 ? plainID : `req-${index}`,
    time: '2026-11-01T12:00:00Z',
    alias: 'journey-one',
    key_id: key.id,
    tenant_id: tenant.id,
    state: 'success',
    operation_type: 'token_request',
    usage_unit: 'tokens',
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
  if (path === `/admin/api/workspace/requests/${plainID}`) return json(requestRow(0));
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

function latestQuery(): URLSearchParams {
  const queries = recordQueries();
  return queries[queries.length - 1];
}

function noAppliedFilters(params: URLSearchParams): boolean {
  return filterFields.every(name => !params.get(name));
}

function mockExport() {
  const createObjectURL = vi.fn(() => 'blob:export');
  Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: createObjectURL });
  Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: () => {} });
  const anchorClick = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
  return { createObjectURL, anchorClick };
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

const clearButton = () => screen.queryByRole('button', { name: '清除筛选' });

function allInputs(): HTMLInputElement[] {
  return ['公共模型', 'Key ID', '终态', 'Request ID', '起始UTC时间', '截止UTC时间']
    .map(label => screen.getByLabelText(label) as HTMLInputElement);
}

describe('records clear filters', () => {
  it('does not offer clearing without applied conditions', async () => {
    records = () => json({ page: 1, page_size: 25, total: 1, items: [requestRow(0)] });
    await openRecords();
    expect(await screen.findByText(plainID)).toBeInTheDocument();
    expect(clearButton()).toBeNull();

    // Unsubmitted draft input is not an applied condition.
    fireEvent.change(screen.getByLabelText('Request ID'), { target: { value: 'draft-only' } });
    expect(clearButton()).toBeNull();
    expect(recordQueries().some(params => params.get('request_id') === 'draft-only')).toBe(false);

    // Submitting an empty form applies no condition.
    fireEvent.change(screen.getByLabelText('Request ID'), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: '筛选' }));
    await waitFor(() => expect(recordQueries().length).toBeGreaterThan(1));
    expect(clearButton()).toBeNull();
    expect(noAppliedFilters(latestQuery())).toBe(true);

    // Whitespace-only values trim to "not filled in".
    submitFilter({ 'Request ID': '   ', 公共模型: '  ' });
    await waitFor(() => {
      const latest = latestQuery();
      expect(latest.get('request_id')).toBe('');
      expect(latest.get('model')).toBe('');
    });
    expect(clearButton()).toBeNull();
  });

  it('clears all applied conditions, returns to page 1 and keeps tenant and export unfiltered', async () => {
    const { createObjectURL, anchorClick } = mockExport();
    records = url => {
      const filtered = filterFields.some(name => (url.searchParams.get(name) ?? '') !== '');
      if (filtered) {
        const page = Number(url.searchParams.get('page') ?? '1');
        const pageSize = 20;
        const total = 26;
        const start = (page - 1) * pageSize;
        const count = Math.max(0, Math.min(pageSize, total - start));
        return json({ page, page_size: pageSize, total, items: Array.from({ length: count }, (_, offset) => requestRow(start + offset)) });
      }
      return json({ page: 1, page_size: 20, total: 2, items: [requestRow(0), requestRow(1)] });
    };
    await openRecords();
    await screen.findByText(plainID);

    submitFilter({
      公共模型: 'journey-one',
      'Key ID': key.id,
      终态: 'success',
      'Request ID': 'missing-request-id',
      起始UTC时间: '2026-11-01T00:00:00Z',
      截止UTC时间: '2026-11-02T00:00:00Z',
    });
    await waitFor(() => {
      const latest = latestQuery();
      expect(latest.get('model')).toBe('journey-one');
      expect(latest.get('to')).toBe('2026-11-02T00:00:00Z');
    });
    await screen.findByRole('button', { name: '清除筛选' });
    await screen.findByText(/第1页 · 26条/);

    // Move to page 2 while filtered, so clearing must reset the page number.
    fireEvent.click(screen.getByRole('button', { name: '下一页' }));
    await screen.findByText(/第2页 · 26条/);
    expect(latestQuery().get('page')).toBe('2');
    expect(latestQuery().get('model')).toBe('journey-one');

    // The page number is part of the page key, so page 2 remounts the page and
    // the clear control from page 1; click the current mounted button.
    fireEvent.click(screen.getByRole('button', { name: '清除筛选' }));
    await waitFor(() => {
      const latest = latestQuery();
      expect(latest.get('page')).toBe('1');
      expect(noAppliedFilters(latest)).toBe(true);
    });
    expect(latestQuery().get('tenant')).toBe(tenant.id);
    await screen.findByText(/第1页 · 2条/);
    expect(clearButton()).toBeNull();
    expect(allInputs().every(input => input.value === '')).toBe(true);
    expect(document.getElementById('page-title')?.textContent).toBe('调用日志');
    expect((screen.getByLabelText('当前租户') as HTMLSelectElement).value).toBe(tenant.id);
    expect(screen.getByText(plainID)).toBeInTheDocument();

    fireEvent.click(await screen.findByRole('button', { name: '导出筛选' }));
    await waitFor(() => expect(calls.some(call => call.url.startsWith('/admin/api/workspace/requests/export?'))).toBe(true));
    const exportCall = calls.filter(call => call.url.includes('workspace/requests/export')).pop()!;
    const exportParams = new URL('http://localhost' + exportCall.url).searchParams;
    expect(noAppliedFilters(exportParams)).toBe(true);
    expect(exportParams.get('tenant')).toBe(tenant.id);
    await waitFor(() => expect(createObjectURL).toHaveBeenCalledTimes(1));
    anchorClick.mockRestore();
  });

  it('clears a programmatic Key history filter', async () => {
    records = url => {
      const wanted = url.searchParams.get('key');
      return wanted
        ? json({ page: 1, page_size: 25, total: 1, items: [requestRow(0)] })
        : json({ page: 1, page_size: 25, total: 2, items: [requestRow(0), requestRow(1)] });
    };
    renderApp();
    await screen.findByRole('button', { name: 'API Keys' });
    fireEvent.click(screen.getByRole('button', { name: 'API Keys' }));
    fireEvent.click(await screen.findByRole('button', { name: '历史' }));
    await waitFor(() => expect(document.getElementById('page-title')?.textContent).toBe('调用日志'));
    const keyField = (await screen.findByLabelText('Key ID')) as HTMLInputElement;
    expect(keyField.value).toBe(key.id);
    expect(await screen.findByRole('button', { name: '清除筛选' })).toBeInTheDocument();
    expect(latestQuery().get('key')).toBe(key.id);

    fireEvent.click(screen.getByRole('button', { name: '清除筛选' }));
    await waitFor(() => {
      const latest = latestQuery();
      expect(latest.get('page')).toBe('1');
      expect(noAppliedFilters(latest)).toBe(true);
    });
    expect((screen.getByLabelText('Key ID') as HTMLInputElement).value).toBe('');
    expect(clearButton()).toBeNull();
    await screen.findByText(/第1页 · 2条/);
  });

  it('clears a filter set from request detail "在当前范围查看日志"', async () => {
    records = url => {
      const wanted = url.searchParams.get('request_id');
      return wanted
        ? json({ page: 1, page_size: 25, total: 1, items: [requestRow(0)] })
        : json({ page: 1, page_size: 25, total: 1, items: [requestRow(0)] });
    };
    await openRecords();
    await screen.findByText(plainID);
    fireEvent.click(await screen.findByRole('button', { name: '详情 / 核对' }));
    fireEvent.click(await screen.findByRole('button', { name: '在当前范围查看日志' }));
    await waitFor(() => expect(latestQuery().get('request_id')).toBe(plainID));
    expect(((await screen.findByLabelText('Request ID')) as HTMLInputElement).value).toBe(plainID);
    expect(await screen.findByRole('button', { name: '清除筛选' })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '清除筛选' }));
    await waitFor(() => {
      const latest = latestQuery();
      expect(latest.get('page')).toBe('1');
      expect(noAppliedFilters(latest)).toBe(true);
    });
    expect((screen.getByLabelText('Request ID') as HTMLInputElement).value).toBe('');
    expect(clearButton()).toBeNull();
  });

  it('clears zero-result filters back to the unfiltered rows', async () => {
    records = url => {
      const requestID = url.searchParams.get('request_id');
      const model = url.searchParams.get('model');
      if (requestID && !model) return json({ page: 1, page_size: 25, total: 0, items: [] });
      if (requestID || model) return json({ page: 1, page_size: 25, total: 0, items: [] });
      return json({ page: 1, page_size: 25, total: 1, items: [requestRow(0)] });
    };
    await openRecords();
    expect(await screen.findByText(plainID)).toBeInTheDocument();

    submitFilter({ 'Request ID': 'missing-request-id' });
    await screen.findByText('未找到该 Request ID 对应的请求，请确认 ID 完整无误');
    const clear = await screen.findByRole('button', { name: '清除筛选' });
    fireEvent.click(clear);
    await screen.findByText(plainID);
    expect(screen.queryByText('未找到该 Request ID 对应的请求，请确认 ID 完整无误')).toBeNull();
    expect((screen.getByLabelText('Request ID') as HTMLInputElement).value).toBe('');
    expect(clearButton()).toBeNull();
    expect(noAppliedFilters(latestQuery())).toBe(true);
    expect(latestQuery().get('page')).toBe('1');

    submitFilter({ 'Request ID': 'missing-request-id', 终态: 'success' });
    await screen.findByText('当前筛选条件下无匹配请求，请调整或清空筛选后重试');
    fireEvent.click(await screen.findByRole('button', { name: '清除筛选' }));
    await screen.findByText(plainID);
    expect(screen.queryByText('当前筛选条件下无匹配请求，请调整或清空筛选后重试')).toBeNull();
    expect((screen.getByLabelText('Request ID') as HTMLInputElement).value).toBe('');
    expect((screen.getByLabelText('终态') as HTMLInputElement).value).toBe('');
    expect(noAppliedFilters(latestQuery())).toBe(true);
  });

  it('clears an invalid-time error and reloads without the old error or export conditions', async () => {
    const { createObjectURL, anchorClick } = mockExport();
    records = url => {
      if (url.searchParams.get('from') === 'not-a-time') return json({ error: { code: 'invalid_time_filter' } }, 400);
      const wanted = url.searchParams.get('request_id');
      return wanted
        ? json({ page: 1, page_size: 25, total: 1, items: [requestRow(0)] })
        : json({ page: 1, page_size: 25, total: 3, items: [requestRow(0), requestRow(1), requestRow(2)] });
    };
    await openRecords();
    expect(await screen.findByText(plainID)).toBeInTheDocument();

    submitFilter({ 'Request ID': plainID, '起始UTC时间': 'not-a-time' });
    await screen.findByText(/读取失败：时间筛选无效/);
    expect(screen.queryByText(plainID)).toBeNull();
    const clear = await screen.findByRole('button', { name: '清除筛选' });
    expect(clear.closest('.error')).toBeNull();
    expect((screen.getByLabelText('起始UTC时间') as HTMLInputElement).value).toBe('not-a-time');

    fireEvent.click(clear);
    await waitFor(() => {
      const latest = latestQuery();
      expect(latest.get('page')).toBe('1');
      expect(noAppliedFilters(latest)).toBe(true);
    });
    await screen.findByText(plainID);
    expect(screen.queryByText(/读取失败：/)).toBeNull();
    expect(allInputs().every(input => input.value === '')).toBe(true);
    expect(clearButton()).toBeNull();
    await screen.findByText(/第1页 · 3条/);
    expect(document.getElementById('page-title')?.textContent).toBe('调用日志');
    expect((screen.getByLabelText('当前租户') as HTMLSelectElement).value).toBe(tenant.id);

    fireEvent.click(await screen.findByRole('button', { name: '导出筛选' }));
    await waitFor(() => expect(calls.some(call => call.url.startsWith('/admin/api/workspace/requests/export?'))).toBe(true));
    const exportCall = calls.filter(call => call.url.includes('workspace/requests/export')).pop()!;
    const exportParams = new URL('http://localhost' + exportCall.url).searchParams;
    expect(noAppliedFilters(exportParams)).toBe(true);
    expect(exportParams.get('tenant')).toBe(tenant.id);
    await waitFor(() => expect(createObjectURL).toHaveBeenCalledTimes(1));
    anchorClick.mockRestore();
  });

  it('shows only the new unfiltered read failure after clearing and recovers on retry', async () => {
    let failUnfiltered = false;
    records = url => {
      if (url.searchParams.get('from') === 'not-a-time') return json({ error: { code: 'invalid_time_filter' } }, 400);
      if (failUnfiltered) return json({ error: { code: 'storage_unavailable' } }, 503);
      const wanted = url.searchParams.get('request_id');
      return wanted
        ? json({ page: 1, page_size: 25, total: 1, items: [requestRow(0)] })
        : json({ page: 1, page_size: 25, total: 1, items: [requestRow(0)] });
    };
    await openRecords();
    await screen.findByText(plainID);
    submitFilter({ 'Request ID': plainID, '起始UTC时间': 'not-a-time' });
    await screen.findByText(/读取失败：时间筛选无效/);

    failUnfiltered = true;
    fireEvent.click(await screen.findByRole('button', { name: '清除筛选' }));
    await waitFor(() => {
      expect(latestQuery().get('page')).toBe('1');
      expect(noAppliedFilters(latestQuery())).toBe(true);
    });
    await screen.findByText(/读取失败：/);
    expect(screen.queryByText(/时间筛选无效/)).toBeNull();
    expect(allInputs().every(input => input.value === '')).toBe(true);
    expect(clearButton()).toBeNull();

    failUnfiltered = false;
    fireEvent.click(screen.getByRole('button', { name: '重试读取' }));
    await screen.findByText(plainID);
    expect(screen.queryByText(/读取失败：/)).toBeNull();
  });
});
