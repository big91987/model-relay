import { fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderApp } from './app-harness';

// Offline reproduction of the shared filter form's "最近 1 小时" / "最近 24 小时" /
// "最近 7 天" quick ranges. Both the usage and records pages use the same
// FilterForm, so the same UTC format and exact 1h/24h/168h difference must apply
// on both. Quick items only edit the local draft: they never query, never export
// and never touch the applied filters or the records "清除筛选" state. The clock
// is controlled by faking only Date so waitFor's real timers keep working.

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

type Call = { method: string; url: string; body?: any };

let calls: Call[] = [];
let usageResponder: (url: URL) => Response = url => usageReport(url);
let recordsResponder: (url: URL) => Response = url => recordsReport(url);

function json(value: unknown, status = 200): Response {
  return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
}

function totals(requests = 0) {
  return {
    requests,
    fee_micro_usd: '0',
    cost_micro_usd: '0',
    reserved_micro_usd: '0',
    pending: 0,
    confirmed_requests: requests,
    pending_requests: 0,
    not_charged_requests: 0,
    zero_fee_requests: 0,
  };
}

function usageReport(url: URL): Response {
  return json({
    items: [
      {
        display_name: 'Journey One',
        model_id: 'journey-one',
        requests: 1,
        confirmed_input_tokens: 3,
        confirmed_output_tokens: 4,
        fee_micro_usd: '14',
        cost_micro_usd: '4',
        pending: 0,
        reserved_micro_usd: '0',
        confirmed_requests: 1,
        pending_requests: 0,
        not_charged_requests: 0,
        zero_fee_requests: 0,
      },
    ],
    totals: totals(1),
    applied_time: { from: url.searchParams.get('from') ?? '', to: url.searchParams.get('to') ?? '' },
    currency: 'USD',
    unknown_is_not_zero: true,
  });
}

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

function recordsReport(url: URL): Response {
  if ((url.searchParams.get('from') ?? '').includes('not-a-time')) {
    return json({ error: { code: 'invalid_time_filter' } }, 400);
  }
  return json({ page: 1, page_size: 25, total: 1, items: [requestRow(0)] });
}

function handle(url: URL, method: string): Response {
  const path = url.pathname;
  if (path === '/healthz') return json({ version: 'test', storage_schema: 3 });
  if (path === '/admin/api/session') {
    return json({ user: { id: 'user-owner', account: 'owner@example.test', platform: false }, csrf: 'csrf', expires_at: '2099-01-01T00:00:00Z' });
  }
  if (path === '/admin/api/tenants') return json([tenant]);
  if (path === `/admin/api/tenants/${tenant.id}/keys`) return json([key]);
  if (path === '/admin/api/usage') return usageResponder(url);
  if (path === '/admin/api/usage/export') {
    return new Response('model,requests\njourney-one,1\n', { status: 200, headers: { 'Content-Type': 'text/csv' } });
  }
  if (path === '/admin/api/workspace/requests') return recordsResponder(url);
  if (path === '/admin/api/workspace/requests/export') {
    return new Response('id,tenant_id\nreq-1,tenant-alpha\n', { status: 200, headers: { 'Content-Type': 'text/csv' } });
  }
  return json({ error: { code: 'not_found' } }, 404);
}

beforeEach(() => {
  calls = [];
  usageResponder = url => usageReport(url);
  recordsResponder = url => recordsReport(url);
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(new Date('2026-01-01T00:30:45.789Z'));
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
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

function mockDownload() {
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

function input(label: string): HTMLInputElement {
  return screen.getByLabelText(label) as HTMLInputElement;
}

const QUICK_NAMES = ['最近 1 小时', '最近 24 小时', '最近 7 天'] as const;
const SEVEN_DAYS_MS = 7 * 24 * 3600 * 1000;

function quick(name: (typeof QUICK_NAMES)[number]): HTMLButtonElement {
  return screen.getByRole('button', { name }) as HTMLButtonElement;
}

function queryCalls(prefix: string): URLSearchParams[] {
  return calls
    .filter(call => call.method === 'GET' && new URL('http://localhost' + call.url).pathname === prefix)
    .map(call => new URL('http://localhost' + call.url).searchParams);
}

function exportCalls(prefix: string): URLSearchParams[] {
  return calls
    .filter(call => new URL('http://localhost' + call.url).pathname === prefix)
    .map(call => new URL('http://localhost' + call.url).searchParams);
}

const UTC_FORMAT = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/;

function secondsBetween(from: string, to: string): number {
  return (Date.parse(to) - Date.parse(from)) / 1000;
}

function quickGroup(): HTMLElement {
  return screen.getByRole('group', { name: '最近时间范围' });
}

function submitFilter() {
  fireEvent.click(screen.getByRole('button', { name: '筛选' }));
}

describe('shared FilterForm quick recent ranges', () => {
  it('shows all three type="button" quick items on usage without submitting', async () => {
    await openUsage();
    for (const name of QUICK_NAMES) {
      const button = quick(name);
      expect(button.getAttribute('type')).toBe('button');
      expect(quickGroup()).toContainElement(button);
    }
    expect(input('起始UTC时间').value).toBe('');
    expect(input('截止UTC时间').value).toBe('');
  });

  it('shows all three quick items on the records page too', async () => {
    await openRecords();
    for (const name of QUICK_NAMES) {
      const button = quick(name);
      expect(button.getAttribute('type')).toBe('button');
      expect(quickGroup()).toContainElement(button);
    }
  });

  it('fills UTC values with an exact 1h/24h/168h difference across midnight and year boundaries', async () => {
    await openUsage();
    const initialQueries = queryCalls('/admin/api/usage').length;

    fireEvent.click(quick('最近 1 小时'));
    expect(input('起始UTC时间').value).toBe('2025-12-31T23:30:45Z');
    expect(input('截止UTC时间').value).toBe('2026-01-01T00:30:45Z');
    expect(input('起始UTC时间').value).toMatch(UTC_FORMAT);
    expect(input('截止UTC时间').value).toMatch(UTC_FORMAT);
    expect(secondsBetween(input('起始UTC时间').value, input('截止UTC时间').value)).toBe(3600);

    fireEvent.click(quick('最近 24 小时'));
    expect(input('起始UTC时间').value).toBe('2025-12-31T00:30:45Z');
    expect(input('截止UTC时间').value).toBe('2026-01-01T00:30:45Z');
    expect(secondsBetween(input('起始UTC时间').value, input('截止UTC时间').value)).toBe(86400);

    fireEvent.click(quick('最近 7 天'));
    expect(input('起始UTC时间').value).toBe('2025-12-25T00:30:45Z');
    expect(input('截止UTC时间').value).toBe('2026-01-01T00:30:45Z');
    expect(input('起始UTC时间').value).toMatch(UTC_FORMAT);
    expect(input('截止UTC时间').value).toMatch(UTC_FORMAT);
    expect(secondsBetween(input('起始UTC时间').value, input('截止UTC时间').value)).toBe(7 * 86400);

    // Same-click instant, not Date.now drift between from and to.
    expect(queryCalls('/admin/api/usage').length).toBe(initialQueries);
  });

  it('computes the 7d range across a month boundary with an exact 168-hour span', async () => {
    vi.setSystemTime(new Date('2026-11-02T08:00:00.000Z'));
    await openRecords();
    fireEvent.click(quick('最近 7 天'));
    expect(input('起始UTC时间').value).toBe('2026-10-26T08:00:00Z');
    expect(input('截止UTC时间').value).toBe('2026-11-02T08:00:00Z');
    expect(secondsBetween(input('起始UTC时间').value, input('截止UTC时间').value)).toBe(604800);
  });

  it('computes the 24h and 7d ranges across a leap-year February end', async () => {
    vi.setSystemTime(new Date('2028-03-01T00:10:00.000Z'));
    await openUsage();
    fireEvent.click(quick('最近 24 小时'));
    expect(input('起始UTC时间').value).toBe('2028-02-29T00:10:00Z');
    expect(input('截止UTC时间').value).toBe('2028-03-01T00:10:00Z');
    expect(secondsBetween(input('起始UTC时间').value, input('截止UTC时间').value)).toBe(86400);

    fireEvent.click(quick('最近 7 天'));
    expect(input('起始UTC时间').value).toBe('2028-02-23T00:10:00Z');
    expect(input('截止UTC时间').value).toBe('2028-03-01T00:10:00Z');
    expect(secondsBetween(input('起始UTC时间').value, input('截止UTC时间').value)).toBe(604800);
  });

  it('preserves other draft fields including untrimmed whitespace on records', async () => {
    await openRecords();
    fireEvent.change(input('公共模型'), { target: { value: '  journey-one  ' } });
    fireEvent.change(input('Key ID'), { target: { value: ' ' + key.id } });
    fireEvent.change(input('终态'), { target: { value: 'success ' } });
    fireEvent.change(input('Request ID'), { target: { value: ' ' + plainID + '  ' } });

    fireEvent.click(quick('最近 1 小时'));
    expect(input('公共模型').value).toBe('  journey-one  ');
    expect(input('Key ID').value).toBe(' ' + key.id);
    expect(input('终态').value).toBe('success ');
    expect(input('Request ID').value).toBe(' ' + plainID + '  ');
    expect(input('起始UTC时间').value).toBe('2025-12-31T23:30:45Z');
    expect(input('截止UTC时间').value).toBe('2026-01-01T00:30:45Z');

    fireEvent.click(quick('最近 7 天'));
    expect(input('公共模型').value).toBe('  journey-one  ');
    expect(input('Key ID').value).toBe(' ' + key.id);
    expect(input('终态').value).toBe('success ');
    expect(input('Request ID').value).toBe(' ' + plainID + '  ');
    expect(input('起始UTC时间').value).toBe('2025-12-25T00:30:45Z');
    expect(input('截止UTC时间').value).toBe('2026-01-01T00:30:45Z');
    expect(secondsBetween(input('起始UTC时间').value, input('截止UTC时间').value)).toBe(604800);
  });

  it('does not query, export or alter applied filters until submitted', async () => {
    const { createObjectURL, anchorClick } = mockDownload();
    await openRecords();
    await screen.findByText(plainID);
    const before = calls.length;

    fireEvent.click(quick('最近 1 小时'));
    expect(calls.length).toBe(before);
    expect(screen.queryByRole('button', { name: '清除筛选' })).toBeNull();

    // Export before submitting still uses the old applied scope (no time range).
    fireEvent.click(await screen.findByRole('button', { name: '导出筛选' }));
    await waitFor(() => expect(exportCalls('/admin/api/workspace/requests/export').length).toBe(1));
    const draftExport = exportCalls('/admin/api/workspace/requests/export')[0];
    expect(draftExport.get('from')).toBeNull();
    expect(draftExport.get('to')).toBeNull();

    // Apply an old range, then start a new quick draft and export: still old.
    fireEvent.change(input('起始UTC时间'), { target: { value: '2026-11-01T00:00:00Z' } });
    fireEvent.change(input('截止UTC时间'), { target: { value: '2026-11-02T00:00:00Z' } });
    submitFilter();
    await waitFor(() => expect(queryCalls('/admin/api/workspace/requests').pop()?.get('from')).toBe('2026-11-01T00:00:00Z'));
    await screen.findByRole('button', { name: '清除筛选' });

    const callsBeforeQuick = calls.length;
    fireEvent.click(quick('最近 24 小时'));
    expect(calls.length).toBe(callsBeforeQuick);
    expect(screen.getByRole('button', { name: '清除筛选' })).toBeInTheDocument();
    expect(input('起始UTC时间').value).toBe('2025-12-31T00:30:45Z');

    fireEvent.click(await screen.findByRole('button', { name: '导出筛选' }));
    await waitFor(() => expect(exportCalls('/admin/api/workspace/requests/export').length).toBe(2));
    const oldExport = exportCalls('/admin/api/workspace/requests/export')[1];
    expect(oldExport.get('from')).toBe('2026-11-01T00:00:00Z');
    expect(oldExport.get('to')).toBe('2026-11-02T00:00:00Z');

    // A 7-day draft stays local too: no query, no change to the applied export.
    const callsBeforeWeek = calls.length;
    fireEvent.click(quick('最近 7 天'));
    expect(calls.length).toBe(callsBeforeWeek);
    expect(screen.getByRole('button', { name: '清除筛选' })).toBeInTheDocument();
    expect(input('起始UTC时间').value).toBe('2025-12-25T00:30:45Z');
    expect(input('截止UTC时间').value).toBe('2026-01-01T00:30:45Z');

    fireEvent.click(await screen.findByRole('button', { name: '导出筛选' }));
    await waitFor(() => expect(exportCalls('/admin/api/workspace/requests/export').length).toBe(3));
    const weekDraftExport = exportCalls('/admin/api/workspace/requests/export')[2];
    expect(weekDraftExport.get('from')).toBe('2026-11-01T00:00:00Z');
    expect(weekDraftExport.get('to')).toBe('2026-11-02T00:00:00Z');
    await waitFor(() => expect(createObjectURL).toHaveBeenCalled());
    anchorClick.mockRestore();
  });

  it('submits the actual edited input (trimmed) and exports the new applied range', async () => {
    const { createObjectURL, anchorClick } = mockDownload();
    await openUsage();
    const before = queryCalls('/admin/api/usage').length;

    fireEvent.click(quick('最近 24 小时'));
    expect(queryCalls('/admin/api/usage').length).toBe(before);

    fireEvent.click(quick('最近 7 天'));
    expect(input('起始UTC时间').value).toBe('2025-12-25T00:30:45Z');
    expect(input('截止UTC时间').value).toBe('2026-01-01T00:30:45Z');
    expect(queryCalls('/admin/api/usage').length).toBe(before);

    // Usage export before submit is unfiltered, including with a 7-day draft.
    fireEvent.click(await screen.findByRole('button', { name: '导出当前筛选' }));
    await waitFor(() => expect(exportCalls('/admin/api/usage/export').length).toBe(1));
    expect(exportCalls('/admin/api/usage/export')[0].get('from')).toBeNull();
    expect(exportCalls('/admin/api/usage/export')[0].get('to')).toBeNull();

    // Hand-edit both values with surrounding whitespace; submit uses the edit.
    fireEvent.change(input('起始UTC时间'), { target: { value: ' 2026-01-01T00:00:00Z ' } });
    fireEvent.change(input('截止UTC时间'), { target: { value: ' 2026-01-01T01:00:00Z ' } });
    submitFilter();
    await waitFor(() => expect(queryCalls('/admin/api/usage').length).toBeGreaterThan(before));
    const query = queryCalls('/admin/api/usage').pop()!;
    expect(query.get('from')).toBe('2026-01-01T00:00:00Z');
    expect(query.get('to')).toBe('2026-01-01T01:00:00Z');

    fireEvent.click(await screen.findByRole('button', { name: '导出当前筛选' }));
    await waitFor(() => expect(exportCalls('/admin/api/usage/export').length).toBe(2));
    expect(exportCalls('/admin/api/usage/export')[1].get('from')).toBe('2026-01-01T00:00:00Z');
    expect(exportCalls('/admin/api/usage/export')[1].get('to')).toBe('2026-01-01T01:00:00Z');
    await waitFor(() => expect(createObjectURL).toHaveBeenCalled());
    anchorClick.mockRestore();
  });

  it('recomputes from the current click time on every use, even after manual edits', async () => {
    await openUsage();
    fireEvent.click(quick('最近 1 小时'));
    expect(input('截止UTC时间').value).toBe('2026-01-01T00:30:45Z');

    vi.setSystemTime(new Date('2026-03-02T05:15:20.000Z'));
    fireEvent.click(quick('最近 1 小时'));
    expect(input('起始UTC时间').value).toBe('2026-03-02T04:15:20Z');
    expect(input('截止UTC时间').value).toBe('2026-03-02T05:15:20Z');

    // Manual rewrite must not stick when the quick item is used again.
    fireEvent.change(input('起始UTC时间'), { target: { value: '2020-01-01T00:00:00Z' } });
    fireEvent.change(input('截止UTC时间'), { target: { value: '2020-01-02T00:00:00Z' } });
    vi.setSystemTime(new Date('2026-03-02T06:45:10.000Z'));
    fireEvent.click(quick('最近 24 小时'));
    expect(input('起始UTC时间').value).toBe('2026-03-01T06:45:10Z');
    expect(input('截止UTC时间').value).toBe('2026-03-02T06:45:10Z');

    vi.setSystemTime(new Date('2026-03-10T12:00:00.000Z'));
    fireEvent.click(quick('最近 7 天'));
    expect(input('起始UTC时间').value).toBe('2026-03-03T12:00:00Z');
    expect(input('截止UTC时间').value).toBe('2026-03-10T12:00:00Z');
    expect(secondsBetween(input('起始UTC时间').value, input('截止UTC时间').value)).toBe(SEVEN_DAYS_MS / 1000);
  });

  it('recovers from an invalid-time error by filling a quick range and submitting', async () => {
    await openRecords();
    await screen.findByText(plainID);

    fireEvent.change(input('起始UTC时间'), { target: { value: 'not-a-time' } });
    submitFilter();
    await screen.findByText(/读取失败：时间筛选无效/);
    expect(input('起始UTC时间').value).toBe('not-a-time');
    expect(input('起始UTC时间').disabled).toBe(false);

    fireEvent.click(quick('最近 1 小时'));
    expect(input('起始UTC时间').value).toBe('2025-12-31T23:30:45Z');
    expect(input('截止UTC时间').value).toBe('2026-01-01T00:30:45Z');
    submitFilter();
    await screen.findByText(plainID);
    await waitFor(() => expect(screen.queryByText(/读取失败：/)).toBeNull());
    const query = queryCalls('/admin/api/workspace/requests').pop()!;
    expect(query.get('from')).toBe('2025-12-31T23:30:45Z');
    expect(query.get('to')).toBe('2026-01-01T00:30:45Z');

    // The 7-day quick range also recovers from the invalid-time error state.
    fireEvent.change(input('起始UTC时间'), { target: { value: 'not-a-time' } });
    submitFilter();
    await screen.findByText(/读取失败：时间筛选无效/);
    fireEvent.click(quick('最近 7 天'));
    expect(input('起始UTC时间').value).toBe('2025-12-25T00:30:45Z');
    expect(input('截止UTC时间').value).toBe('2026-01-01T00:30:45Z');
    submitFilter();
    await screen.findByText(plainID);
    await waitFor(() => expect(screen.queryByText(/读取失败：/)).toBeNull());
    const weekQuery = queryCalls('/admin/api/workspace/requests').pop()!;
    expect(weekQuery.get('from')).toBe('2025-12-25T00:30:45Z');
    expect(weekQuery.get('to')).toBe('2026-01-01T00:30:45Z');
  });

  it('recovers usage from an invalid-time error with the 7d quick range', async () => {
    await openUsage();
    fireEvent.change(input('起始UTC时间'), { target: { value: 'not-a-time' } });
    submitFilter();
    await waitFor(() => expect(queryCalls('/admin/api/usage').length).toBeGreaterThan(1));

    fireEvent.click(quick('最近 7 天'));
    expect(input('起始UTC时间').value).toBe('2025-12-25T00:30:45Z');
    expect(input('截止UTC时间').value).toBe('2026-01-01T00:30:45Z');
    submitFilter();
    await waitFor(() => {
      const query = queryCalls('/admin/api/usage').pop()!;
      expect(query.get('from')).toBe('2025-12-25T00:30:45Z');
      expect(query.get('to')).toBe('2026-01-01T00:30:45Z');
    });
  });

  it('submits the displayed 7d range, excludes drafts from export and clears back to unfiltered on usage', async () => {
    const { createObjectURL, anchorClick } = mockDownload();
    await openUsage();
    const initialQueries = queryCalls('/admin/api/usage').length;

    fireEvent.click(quick('最近 7 天'));
    const shownFrom = input('起始UTC时间').value;
    const shownTo = input('截止UTC时间').value;
    expect(shownFrom).toBe('2025-12-25T00:30:45Z');
    expect(shownTo).toBe('2026-01-01T00:30:45Z');
    expect(queryCalls('/admin/api/usage').length).toBe(initialQueries);
    expect(screen.queryByRole('button', { name: '清除筛选' })).toBeNull();

    // Unsubmitted 7-day draft does not narrow the export.
    fireEvent.click(await screen.findByRole('button', { name: '导出当前筛选' }));
    await waitFor(() => expect(exportCalls('/admin/api/usage/export').length).toBe(1));
    expect(exportCalls('/admin/api/usage/export')[0].get('from')).toBeNull();
    expect(exportCalls('/admin/api/usage/export')[0].get('to')).toBeNull();

    submitFilter();
    await waitFor(() => expect(queryCalls('/admin/api/usage').length).toBeGreaterThan(initialQueries));
    const query = queryCalls('/admin/api/usage').pop()!;
    expect(query.get('from')).toBe(shownFrom);
    expect(query.get('to')).toBe(shownTo);
    await screen.findByRole('button', { name: '清除筛选' });

    fireEvent.click(await screen.findByRole('button', { name: '导出当前筛选' }));
    await waitFor(() => expect(exportCalls('/admin/api/usage/export').length).toBe(2));
    expect(exportCalls('/admin/api/usage/export')[1].get('from')).toBe(shownFrom);
    expect(exportCalls('/admin/api/usage/export')[1].get('to')).toBe(shownTo);

    fireEvent.click(screen.getByRole('button', { name: '清除筛选' }));
    await waitFor(() => {
      const cleared = queryCalls('/admin/api/usage').pop()!;
      expect(filterFields.every(name => !cleared.get(name))).toBe(true);
    });
    await waitFor(() => expect(input('起始UTC时间').value).toBe(''));
    expect(input('截止UTC时间').value).toBe('');
    expect(screen.queryByRole('button', { name: '清除筛选' })).toBeNull();
    await waitFor(() => expect(createObjectURL).toHaveBeenCalled());
    anchorClick.mockRestore();
  });

  it('keeps the records clear action tied to applied filters and resets quick drafts', async () => {
    await openRecords();
    await screen.findByText(plainID);

    // Quick draft alone is not an applied condition.
    fireEvent.click(quick('最近 24 小时'));
    expect(screen.queryByRole('button', { name: '清除筛选' })).toBeNull();

    submitFilter();
    await waitFor(() => expect(queryCalls('/admin/api/workspace/requests').pop()?.get('from')).toBe('2025-12-31T00:30:45Z'));
    await screen.findByRole('button', { name: '清除筛选' });

    fireEvent.click(quick('最近 1 小时'));
    expect(screen.getByRole('button', { name: '清除筛选' })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '清除筛选' }));
    await waitFor(() => {
      const query = queryCalls('/admin/api/workspace/requests').pop()!;
      expect(filterFields.every(name => !query.get(name))).toBe(true);
      expect(query.get('page')).toBe('1');
    });
    await waitFor(() => expect(input('起始UTC时间').value).toBe(''));
    expect(input('截止UTC时间').value).toBe('');
    expect(screen.queryByRole('button', { name: '清除筛选' })).toBeNull();

    // Applying the 7-day quick range uses the displayed time and clearing resets it.
    fireEvent.click(quick('最近 7 天'));
    expect(screen.queryByRole('button', { name: '清除筛选' })).toBeNull();
    const shownFrom = input('起始UTC时间').value;
    const shownTo = input('截止UTC时间').value;
    expect(shownFrom).toBe('2025-12-25T00:30:45Z');
    expect(shownTo).toBe('2026-01-01T00:30:45Z');
    submitFilter();
    await waitFor(() => {
      const query = queryCalls('/admin/api/workspace/requests').pop()!;
      expect(query.get('from')).toBe(shownFrom);
      expect(query.get('to')).toBe(shownTo);
    });
    await screen.findByRole('button', { name: '清除筛选' });
    fireEvent.click(quick('最近 7 天'));
    expect(screen.getByRole('button', { name: '清除筛选' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '清除筛选' }));
    await waitFor(() => {
      const query = queryCalls('/admin/api/workspace/requests').pop()!;
      expect(filterFields.every(name => !query.get(name))).toBe(true);
    });
    await waitFor(() => expect(input('起始UTC时间').value).toBe(''));
    expect(input('截止UTC时间').value).toBe('');
    expect(screen.queryByRole('button', { name: '清除筛选' })).toBeNull();
  });
});
