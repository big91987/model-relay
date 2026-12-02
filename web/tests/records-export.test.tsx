import { fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderApp } from './app-harness';

// The records CSV export reuses the existing button/route. These cases pin the
// user-visible feedback around it: an empty filter result is reported instead
// of downloading a header-only file, and server/network failures surface the
// localized reason while the applied filter stays editable for a retry.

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

function requestRow() {
  return {
    id: 'req-1',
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

type Call = { method: string; url: string };

let calls: Call[] = [];
let exportResponse: () => Response | Promise<Response> = () =>
  new Response('id,time\nreq-1,2026-11-01T12:00:00Z\n', { status: 200, headers: { 'Content-Type': 'text/csv; charset=utf-8', 'X-Export-Rows': '1' } });

function json(value: unknown, status = 200): Response {
  return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
}

function handle(url: URL, _method: string): Response | Promise<Response> {
  const path = url.pathname;
  if (path === '/healthz') return json({ version: 'test', storage_schema: 3 });
  if (path === '/admin/api/session') {
    return json({ user: { id: 'user-owner', account: 'owner@example.test', platform: false }, csrf: 'csrf', expires_at: '2099-01-01T00:00:00Z' });
  }
  if (path === '/admin/api/tenants') return json([tenant]);
  if (path === `/admin/api/tenants/${tenant.id}/keys`) return json([key]);
  if (path === '/admin/api/workspace/requests') {
    return json({ page: 1, page_size: 25, total: 1, items: [requestRow()] });
  }
  if (path === '/admin/api/workspace/requests/export') return exportResponse();
  return json({ error: { code: 'not_found' } }, 404);
}

beforeEach(() => {
  calls = [];
  exportResponse = () =>
    new Response('id,time\nreq-1,2026-11-01T12:00:00Z\n', { status: 200, headers: { 'Content-Type': 'text/csv; charset=utf-8', 'X-Export-Rows': '1' } });
  vi.stubGlobal('fetch', vi.fn(async (input: any, init: any = {}) => {
    const raw = typeof input === 'string' ? input : String(input.url ?? input);
    const url = new URL(raw, 'http://localhost');
    calls.push({ method: init.method ?? 'GET', url: url.pathname + url.search });
    return handle(url, init.method ?? 'GET');
  }));
  window.history.replaceState(null, '', '/admin');
  window.location.hash = '';
});

afterEach(() => {
  vi.unstubAllGlobals();
});

async function openRecords() {
  renderApp();
  await screen.findByRole('button', { name: '调用日志' });
  fireEvent.click(screen.getByRole('button', { name: '调用日志' }));
  await waitFor(() => expect(document.getElementById('page-title')?.textContent).toBe('调用日志'));
  await screen.findByLabelText('Request ID');
}

function stubDownload() {
  const createObjectURL = vi.fn(() => 'blob:export');
  Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: createObjectURL });
  Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: () => {} });
  const anchorClick = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
  return { createObjectURL, anchorClick };
}

describe('records CSV export feedback', () => {
  it('reports an empty filtered export and does not download a header-only file', async () => {
    const { createObjectURL, anchorClick } = stubDownload();
    exportResponse = () => new Response('id,time,tenant_id,fee_status\n', { status: 200, headers: { 'Content-Type': 'text/csv; charset=utf-8', 'X-Export-Rows': '0' } });
    await openRecords();
    fireEvent.click(await screen.findByRole('button', { name: '导出筛选' }));
    await screen.findByText('当前筛选条件下无匹配记录，未导出数据');
    expect(createObjectURL).not.toHaveBeenCalled();
    expect(anchorClick).not.toHaveBeenCalled();
    anchorClick.mockRestore();
  });

  it('keeps the applied filter when the range is too large', async () => {
    const { createObjectURL, anchorClick } = stubDownload();
    exportResponse = () => json({ error: { code: 'export_requires_narrower_filter' } }, 413);
    await openRecords();
    fireEvent.change(screen.getByLabelText('Request ID'), { target: { value: 'req-1' } });
    fireEvent.click(screen.getByRole('button', { name: '筛选' }));
    await waitFor(() => expect(calls.some(call => call.url.includes('request_id=req-1') && !call.url.includes('/export'))).toBe(true));

    fireEvent.click(screen.getByRole('button', { name: '导出筛选' }));
    await screen.findByText('数据过多，请缩小筛选范围后再导出');
    expect((screen.getByLabelText('Request ID') as HTMLInputElement).value).toBe('req-1');
    expect(createObjectURL).not.toHaveBeenCalled();
    anchorClick.mockRestore();
  });

  it('maps an invalid time filter to the localized reason', async () => {
    const { anchorClick } = stubDownload();
    exportResponse = () => json({ error: { code: 'invalid_time_filter' } }, 400);
    await openRecords();
    fireEvent.click(await screen.findByRole('button', { name: '导出筛选' }));
    await screen.findByText('时间筛选无效');
    anchorClick.mockRestore();
  });

  it('maps a storage failure to a retryable message', async () => {
    const { anchorClick } = stubDownload();
    exportResponse = () => json({ error: { code: 'storage_unavailable' } }, 503);
    await openRecords();
    fireEvent.click(await screen.findByRole('button', { name: '导出筛选' }));
    await screen.findByText('存储暂时不可用，请稍后重试');
    anchorClick.mockRestore();
  });

  it('maps a network failure to a retryable message', async () => {
    const { anchorClick } = stubDownload();
    exportResponse = () => Promise.reject(new TypeError('Failed to fetch'));
    await openRecords();
    fireEvent.click(await screen.findByRole('button', { name: '导出筛选' }));
    await screen.findByText('下载失败，请检查网络连接后重试');
    anchorClick.mockRestore();
  });

  it('downloads the CSV when the export reports rows', async () => {
    const { createObjectURL, anchorClick } = stubDownload();
    exportResponse = () => new Response('id,time,fee_status\nreq-1,2026-11-01T12:00:00Z,confirmed\n', { status: 200, headers: { 'Content-Type': 'text/csv; charset=utf-8', 'X-Export-Rows': '1' } });
    await openRecords();
    fireEvent.click(await screen.findByRole('button', { name: '导出筛选' }));
    await waitFor(() => expect(createObjectURL).toHaveBeenCalledTimes(1));
    expect(anchorClick).toHaveBeenCalledTimes(1);
    anchorClick.mockRestore();
  });
});
