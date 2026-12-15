import { fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderApp } from './app-harness';

// Offline reproduction of the usage page "清除筛选" action: applied query
// conditions can be cleared in one click, restoring the unfiltered current
// tenant totals, rows and export, including after zero results, invalid-time
// errors and a failing unfiltered reload. It is never offered for unsubmitted
// drafts or whitespace-only conditions.

const tenant = { id: 'tenant-alpha', name: 'Journey Alpha', active: true, role: 'administrator' };
const knownID = 'req-usage-0001';
const filterFields = ['model', 'key', 'state', 'request_id', 'from', 'to'];

function totals(requests: number) {
  return {
    requests,
    fee_micro_usd: requests === 0 ? '0' : '14',
    cost_micro_usd: requests === 0 ? '0' : '4',
    reserved_micro_usd: '0',
    pending: 0,
    confirmed_requests: requests,
    pending_requests: 0,
    not_charged_requests: 0,
    zero_fee_requests: 0,
  };
}

function group(alias: string, requests: number) {
  return {
    alias,
    display_name: `显示${alias}`,
    model_id: `mdl_${alias}`,
    model_status: 'active',
    names: [`显示${alias}`],
    aliases: [alias],
    requests,
    pending: 0,
    reserved_micro_usd: '0',
    fee_micro_usd: requests === 0 ? '0' : '14',
    cost_micro_usd: requests === 0 ? '0' : '4',
    confirmed_input_tokens: requests,
    confirmed_output_tokens: requests,
    confirmed_requests: requests,
    pending_requests: 0,
    not_charged_requests: 0,
    zero_fee_requests: 0,
  };
}

type Call = { method: string; url: string; body?: any };

let calls: Call[] = [];
let usageResponder: (url: URL) => Response = url => usageReport(url);
let recordsResponder: (url: URL) => Response = () =>
  json({ page: 1, page_size: 25, total: 0, items: [] });

function json(value: unknown, status = 200): Response {
  return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
}

function usageReport(url: URL): Response {
  const requestID = url.searchParams.get('request_id') ?? '';
  const from = url.searchParams.get('from') ?? '';
  const to = url.searchParams.get('to') ?? '';
  if (requestID) {
    const hit = requestID === knownID;
    return json({
      items: hit ? [group('usage-alias-01', 1)] : [],
      totals: totals(hit ? 1 : 0),
      applied_time: { from, to },
      currency: 'USD',
      unknown_is_not_zero: true,
    });
  }
  return json({
    items: [group('usage-alias-01', 27), group('usage-alias-02', 1)],
    totals: totals(27),
    applied_time: { from, to },
    currency: 'USD',
    unknown_is_not_zero: true,
  });
}

function handle(url: URL): Response {
  const path = url.pathname;
  if (path === '/healthz') return json({ version: 'test', storage_schema: 6 });
  if (path === '/admin/api/session') {
    return json({ user: { id: 'user-owner', account: 'owner@example.test', platform: false }, csrf: 'csrf', expires_at: '2099-01-01T00:00:00Z' });
  }
  if (path === '/admin/api/tenants') return json([tenant]);
  if (path === '/admin/api/usage') return usageResponder(url);
  if (path === '/admin/api/usage/export') {
    return new Response('model,requests\nusage-alias-01,27\n', { status: 200, headers: { 'Content-Type': 'text/csv' } });
  }
  if (path === '/admin/api/workspace/requests') return recordsResponder(url);
  return json({ error: { code: 'not_found' } }, 404);
}

beforeEach(() => {
  calls = [];
  usageResponder = url => usageReport(url);
  recordsResponder = () => json({ page: 1, page_size: 25, total: 0, items: [] });
  vi.stubGlobal('fetch', vi.fn(async (input: any, init: any = {}) => {
    const raw = typeof input === 'string' ? input : String(input.url ?? input);
    const url = new URL(raw, 'http://localhost');
    const method = init.method ?? 'GET';
    calls.push({ method, url: url.pathname + url.search, body: init.body });
    return handle(url);
  }));
  window.history.replaceState(null, '', '/admin');
  window.location.hash = '';
});

afterEach(() => {
  vi.unstubAllGlobals();
});

function usageQueries(): URLSearchParams[] {
  return calls
    .filter(call => call.method === 'GET' && call.url.startsWith('/admin/api/usage?'))
    .map(call => new URL('http://localhost' + call.url).searchParams);
}

function latestQuery(): URLSearchParams {
  return usageQueries()[usageQueries().length - 1];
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

async function openUsage() {
  renderApp();
  await screen.findByRole('button', { name: '用量分析' });
  fireEvent.click(screen.getByRole('button', { name: '用量分析' }));
  await waitFor(() => expect(document.getElementById('page-title')?.textContent).toBe('用量分析'));
  await screen.findByLabelText('起始UTC时间');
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

describe('usage clear filters', () => {
  it('does not offer clearing without applied conditions', async () => {
    await openUsage();
    await screen.findByText('共 27 条请求');
    expect(clearButton()).toBeNull();

    // Unsubmitted draft input is not an applied condition and does not query.
    const before = usageQueries().length;
    fireEvent.change(screen.getByLabelText('Request ID'), { target: { value: 'draft-only' } });
    expect(clearButton()).toBeNull();
    expect(usageQueries().length).toBe(before);

    // Submitting an empty form applies no condition.
    fireEvent.change(screen.getByLabelText('Request ID'), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: '筛选' }));
    await waitFor(() => expect(usageQueries().length).toBeGreaterThan(before));
    expect(clearButton()).toBeNull();
    expect((latestQuery().get('request_id') ?? '')).toBe('');

    // Whitespace-only values trim to "not filled in".
    submitFilter({ 'Request ID': '   ', 公共模型: '  ' });
    await waitFor(() => {
      const latest = latestQuery();
      expect(latest.get('request_id') ?? '').toBe('');
      expect(latest.get('model') ?? '').toBe('');
    });
    expect(clearButton()).toBeNull();

    // Quick time items fill the local draft only and never expose clearing.
    const beforeQuick = usageQueries().length;
    fireEvent.click(screen.getByRole('button', { name: '最近 1 小时' }));
    expect((screen.getByLabelText('起始UTC时间') as HTMLInputElement).value).not.toBe('');
    expect(clearButton()).toBeNull();
    expect(usageQueries().length).toBe(beforeQuick);

    // Applying a condition exposes clearing; submitting trims surrounding space.
    fireEvent.change(screen.getByLabelText('Request ID'), { target: { value: `  ${knownID}  ` } });
    fireEvent.click(screen.getByRole('button', { name: '筛选' }));
    await waitFor(() => expect(latestQuery().get('request_id')).toBe(knownID));
    expect(await screen.findByRole('button', { name: '清除筛选' })).toBeInTheDocument();
  });

  it('clears all applied conditions, restores unfiltered totals and keeps tenant and export unfiltered', async () => {
    const { createObjectURL, anchorClick } = mockExport();
    await openUsage();
    await screen.findByText('共 27 条请求');

    submitFilter({ 'Request ID': knownID });
    await waitFor(() => expect(latestQuery().get('request_id')).toBe(knownID));
    await screen.findByText('共 1 条请求');
    expect(clearButton()).toBeInTheDocument();

    // While filtered the export matches the applied condition and tenant.
    fireEvent.click(await screen.findByRole('button', { name: '导出当前筛选' }));
    await waitFor(() => expect(calls.some(call => call.url.startsWith('/admin/api/usage/export?'))).toBe(true));
    const filteredExport = new URL('http://localhost' + calls.filter(call => call.url.includes('usage/export')).pop()!.url).searchParams;
    expect(filteredExport.get('request_id')).toBe(knownID);
    expect(filteredExport.get('tenant')).toBe(tenant.id);
    await waitFor(() => expect(createObjectURL).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '清除筛选' }));
    await waitFor(() => {
      const latest = latestQuery();
      expect(noAppliedFilters(latest)).toBe(true);
      expect(latest.get('tenant')).toBe(tenant.id);
    });
    await screen.findByText('共 27 条请求');
    expect(clearButton()).toBeNull();
    expect(allInputs().every(input => input.value === '')).toBe(true);
    expect(document.getElementById('page-title')?.textContent).toBe('用量分析');
    expect((screen.getByLabelText('当前租户') as HTMLSelectElement).value).toBe(tenant.id);

    fireEvent.click(await screen.findByRole('button', { name: '导出当前筛选' }));
    await waitFor(() => expect(calls.filter(call => call.url.includes('usage/export')).length).toBe(2));
    const unfilteredExport = new URL('http://localhost' + calls.filter(call => call.url.includes('usage/export')).pop()!.url).searchParams;
    expect(noAppliedFilters(unfilteredExport)).toBe(true);
    expect(unfilteredExport.get('tenant')).toBe(tenant.id);
    await waitFor(() => expect(createObjectURL).toHaveBeenCalledTimes(2));
    anchorClick.mockRestore();
  });

  it('clears zero-result filters back to the unfiltered totals and rows', async () => {
    await openUsage();
    await screen.findByText('共 27 条请求');

    submitFilter({ 'Request ID': 'missing-request-id' });
    await screen.findByText('当前筛选范围无请求，无法计算合计。');
    const clear = await screen.findByRole('button', { name: '清除筛选' });
    expect(clear).toBeVisible();

    fireEvent.click(clear);
    await screen.findByText('共 27 条请求');
    expect(screen.queryByText('当前筛选范围无请求，无法计算合计。')).toBeNull();
    expect(screen.queryByText('当前筛选范围无请求')).toBeNull();
    expect((screen.getByLabelText('Request ID') as HTMLInputElement).value).toBe('');
    expect(clearButton()).toBeNull();
    expect(noAppliedFilters(latestQuery())).toBe(true);
    expect(latestQuery().get('tenant')).toBe(tenant.id);
    expect(document.getElementById('page-title')?.textContent).toBe('用量分析');
    expect((screen.getByLabelText('当前租户') as HTMLSelectElement).value).toBe(tenant.id);
  });

  it('clears an invalid-time error, its draft values and reloads without old conditions or export filters', async () => {
    const { createObjectURL, anchorClick } = mockExport();
    usageResponder = url => {
      if (url.searchParams.get('from') === 'not-a-time') return json({ error: { code: 'invalid_time_filter' } }, 400);
      return usageReport(url);
    };
    await openUsage();
    await screen.findByText('共 27 条请求');

    submitFilter({ 'Request ID': knownID, '起始UTC时间': 'not-a-time' });
    await screen.findByText(/读取失败：时间筛选无效/);
    expect((screen.getByLabelText('起始UTC时间') as HTMLInputElement).value).toBe('not-a-time');
    const clear = await screen.findByRole('button', { name: '清除筛选' });
    expect(clear.closest('.error')).toBeNull();

    // An extra unsubmitted draft is cleared too.
    fireEvent.change(screen.getByLabelText('公共模型'), { target: { value: 'extra-draft' } });
    expect(clearButton()).toBeInTheDocument();

    fireEvent.click(clear);
    await waitFor(() => {
      const latest = latestQuery();
      expect(noAppliedFilters(latest)).toBe(true);
      expect(latest.get('tenant')).toBe(tenant.id);
    });
    await screen.findByText('共 27 条请求');
    expect(screen.queryByText(/读取失败：/)).toBeNull();
    expect(allInputs().every(input => input.value === '')).toBe(true);
    expect(clearButton()).toBeNull();
    expect(document.getElementById('page-title')?.textContent).toBe('用量分析');
    expect((screen.getByLabelText('当前租户') as HTMLSelectElement).value).toBe(tenant.id);

    fireEvent.click(await screen.findByRole('button', { name: '导出当前筛选' }));
    await waitFor(() => expect(calls.some(call => call.url.startsWith('/admin/api/usage/export?'))).toBe(true));
    const exportParams = new URL('http://localhost' + calls.filter(call => call.url.includes('usage/export')).pop()!.url).searchParams;
    expect(noAppliedFilters(exportParams)).toBe(true);
    expect(exportParams.get('tenant')).toBe(tenant.id);
    await waitFor(() => expect(createObjectURL).toHaveBeenCalledTimes(1));
    anchorClick.mockRestore();
  });

  it('shows only the new unfiltered read failure after clearing and recovers on retry', async () => {
    let failUnfiltered = false;
    usageResponder = url => {
      if (url.searchParams.get('from') === 'not-a-time') return json({ error: { code: 'invalid_time_filter' } }, 400);
      if (failUnfiltered) return json({ error: { code: 'storage_unavailable' } }, 503);
      return usageReport(url);
    };
    await openUsage();
    await screen.findByText('共 27 条请求');
    submitFilter({ 'Request ID': knownID, '起始UTC时间': 'not-a-time' });
    await screen.findByText(/读取失败：时间筛选无效/);

    failUnfiltered = true;
    fireEvent.click(await screen.findByRole('button', { name: '清除筛选' }));
    await waitFor(() => {
      expect(latestQuery().get('tenant')).toBe(tenant.id);
      expect(noAppliedFilters(latestQuery())).toBe(true);
    });
    await screen.findByText(/读取失败：/);
    expect(screen.queryByText(/时间筛选无效/)).toBeNull();
    expect(allInputs().every(input => input.value === '')).toBe(true);
    expect(clearButton()).toBeNull();

    failUnfiltered = false;
    fireEvent.click(screen.getByRole('button', { name: '重试读取' }));
    await screen.findByText('共 27 条请求');
    expect(screen.queryByText(/读取失败：/)).toBeNull();
    expect(clearButton()).toBeNull();
  });

  it('clears applied filters carried from the records page within the same tenant', async () => {
    recordsResponder = url => {
      const requestID = url.searchParams.get('request_id');
      return json({ page: 1, page_size: 25, total: requestID ? 1 : 2, items: [] });
    };
    await openRecords();
    submitFilter({ 'Request ID': knownID });
    await waitFor(() => {
      const last = calls.filter(call => call.url.startsWith('/admin/api/workspace/requests?')).pop()!;
      expect(new URL('http://localhost' + last.url).searchParams.get('request_id')).toBe(knownID);
    });

    fireEvent.click(screen.getByRole('button', { name: '用量分析' }));
    await waitFor(() => expect(document.getElementById('page-title')?.textContent).toBe('用量分析'));
    await waitFor(() => expect(latestQuery().get('request_id')).toBe(knownID));
    expect((screen.getByLabelText('Request ID') as HTMLInputElement).value).toBe(knownID);
    expect(await screen.findByRole('button', { name: '清除筛选' })).toBeInTheDocument();
    expect(latestQuery().get('tenant')).toBe(tenant.id);

    fireEvent.click(screen.getByRole('button', { name: '清除筛选' }));
    await waitFor(() => {
      const latest = latestQuery();
      expect(noAppliedFilters(latest)).toBe(true);
      expect(latest.get('tenant')).toBe(tenant.id);
    });
    await screen.findByText('共 27 条请求');
    expect((screen.getByLabelText('Request ID') as HTMLInputElement).value).toBe('');
    expect(clearButton()).toBeNull();
    expect(document.getElementById('page-title')?.textContent).toBe('用量分析');
  });
});
