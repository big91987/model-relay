import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderApp } from './app-harness';

// Offline reproduction of the usage page's key-grouped reconciliation view:
// stable Key ID grouping with safe names/statuses, unknown and missing rows,
// group switching that keeps drafts and applied filters, row filtering with
// one-step undo, export independence from the grouping dimension, and failed
// or late reads that never present old scope results as current.

const tenants = [
  { id: 'tenant-alpha', name: 'Journey Alpha', active: true, role: 'administrator' },
  { id: 'tenant-beta', name: 'Journey Beta', active: true, role: 'administrator' },
];

type Totals = {
  requests: number;
  fee_micro_usd: string;
  cost_micro_usd: string;
  reserved_micro_usd: string;
  pending: number;
  confirmed_requests: number;
  pending_requests: number;
  not_charged_requests: number;
  zero_fee_requests: number;
};

function totals(overrides: Partial<Totals> = {}): Totals {
  return {
    requests: 0,
    fee_micro_usd: '0',
    cost_micro_usd: '0',
    reserved_micro_usd: '0',
    pending: 0,
    confirmed_requests: 0,
    pending_requests: 0,
    not_charged_requests: 0,
    zero_fee_requests: 0,
    ...overrides,
  };
}

function keyRow(overrides: Record<string, any> = {}) {
  return {
    key_id: 'key-a',
    name: 'Shared Name',
    key_status: 'active',
    ...totals({ requests: 1, fee_micro_usd: '5', cost_micro_usd: '1', confirmed_requests: 1 }),
    ...overrides,
  };
}

function modelRow(alias: string) {
  return {
    alias,
    display_name: `显示${alias}`,
    model_id: `mdl-${alias}`,
    model_status: 'active',
    names: [`显示${alias}`],
    aliases: [alias],
    confirmed_input_tokens: 1,
    confirmed_output_tokens: 1,
    ...totals({ requests: 1, fee_micro_usd: '3', cost_micro_usd: '1', confirmed_requests: 1 }),
  };
}

const unknownZero = totals();

type Call = { method: string; url: string };

let calls: Call[] = [];
let usageResponder: (url: URL) => Response | Promise<Response> = defaultUsage;

function json(value: unknown, status = 200): Response {
  return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
}

function keyReport(overrides: Record<string, any> = {}) {
  const items = overrides.items ?? [
    keyRow({ key_id: 'key-a', name: 'Shared Name' }),
    keyRow({ key_id: 'key-b', name: 'Shared Name' }),
  ];
  return {
    group_by: 'key',
    items,
    totals: totals({ requests: 2, fee_micro_usd: '10', cost_micro_usd: '2', confirmed_requests: 2 }),
    unknown_key: unknownZero,
    applied_time: { from: '', to: '' },
    currency: 'USD',
    unknown_is_not_zero: true,
    ...overrides,
  };
}

function modelReport(items = [modelRow('alias-alpha')]) {
  return {
    group_by: 'model',
    items,
    totals: totals({ requests: items.length, fee_micro_usd: String(items.length * 3), cost_micro_usd: String(items.length), confirmed_requests: items.length }),
    unknown_identity: unknownZero,
    applied_time: { from: '', to: '' },
    currency: 'USD',
    unknown_is_not_zero: true,
  };
}

function defaultUsage(url: URL): Response {
  if (url.searchParams.get('group_by') === 'key') return json(keyReport());
  return json(modelReport());
}

function handle(url: URL): Response | Promise<Response> {
  const path = url.pathname;
  if (path === '/healthz') return json({ version: 'test', storage_schema: 13 });
  if (path === '/admin/api/session') {
    return json({ user: { id: 'user-owner', account: 'owner@example.test', platform: false }, csrf: 'csrf', expires_at: '2099-01-01T00:00:00Z' });
  }
  if (path === '/admin/api/tenants') return json(tenants);
  if (path === '/admin/api/usage') return usageResponder(url);
  if (path === '/admin/api/usage/export') {
    return new Response('id,key_id\n1,key-a\n', { status: 200, headers: { 'Content-Type': 'text/csv', 'X-Export-Rows': '1' } });
  }
  return json({ error: { code: 'not_found' } }, 404);
}

beforeEach(() => {
  calls = [];
  usageResponder = defaultUsage;
  vi.stubGlobal('fetch', vi.fn(async (input: any, init: any = {}) => {
    const raw = typeof input === 'string' ? input : String(input.url ?? input);
    const url = new URL(raw, 'http://localhost');
    calls.push({ method: init.method ?? 'GET', url: url.pathname + url.search });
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
  const queries = usageQueries();
  return queries[queries.length - 1];
}

function mockExport() {
  const createObjectURL = vi.fn(() => 'blob:export');
  Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: createObjectURL });
  Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: () => {} });
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
}

async function openUsage() {
  renderApp();
  await screen.findByRole('button', { name: '用量分析' });
  fireEvent.click(screen.getByRole('button', { name: '用量分析' }));
  await waitFor(() => expect(document.getElementById('page-title')?.textContent).toBe('用量分析'));
  await screen.findByLabelText('起始UTC时间');
}

async function switchToKey() {
  fireEvent.click(screen.getByRole('button', { name: '按应用 Key' }));
  await waitFor(() => expect(latestQuery().get('group_by')).toBe('key'));
}

function summaryText(): string {
  return document.querySelector('[aria-label="筛选范围费用合计"]')?.textContent ?? '';
}

describe('usage key grouping', () => {
  it('renders distinct safe Key identities, statuses, unknown and missing rows without credentials', async () => {
    usageResponder = url =>
      url.searchParams.get('group_by') !== 'key'
        ? json(modelReport())
        : json(
        keyReport({
          items: [
            keyRow({ key_id: 'key-a', name: 'Shared Name', key_status: 'active' }),
            keyRow({ key_id: 'key-b', name: 'Shared Name', key_status: 'active' }),
            keyRow({ key_id: 'key-rot', name: 'Rotating', key_status: 'rotation_grace', requests: 2, fee_micro_usd: '11', confirmed_requests: 2 }),
            keyRow({ key_id: 'key-off', name: 'Stopped', key_status: 'disabled' }),
            keyRow({ key_id: 'key-rev', name: 'Revoked', key_status: 'revoked' }),
            keyRow({ key_id: 'key-exp', name: 'Expired', key_status: 'expired' }),
            keyRow({ key_id: 'key-missing', name: '', key_status: 'missing', requests: 1, fee_micro_usd: '0', pending_requests: 1, confirmed_requests: 0 }),
            keyRow({ key_id: '', name: '', key_status: 'unknown', requests: 2, fee_micro_usd: '7', reserved_micro_usd: '4', pending_requests: 1, not_charged_requests: 1, zero_fee_requests: 1, confirmed_requests: 0 }),
          ],
          totals: totals({ requests: 2, fee_micro_usd: '7', pending_requests: 2, not_charged_requests: 1, zero_fee_requests: 1 }),
          unknown_key: totals({ requests: 2, fee_micro_usd: '7', reserved_micro_usd: '4', pending_requests: 1, not_charged_requests: 1, zero_fee_requests: 1 }),
        }),
      );
    await openUsage();
    await screen.findByText('共 1 条请求');
    await switchToKey();
    await screen.findByText('分组方式：按应用 Key（Key ID 为稳定归属，名称取自当前配置）。');

    expect(screen.getAllByText('Shared Name').length).toBe(2);
    expect(screen.getByText('key-a')).toBeTruthy();
    expect(screen.getByText('key-b')).toBeTruthy();
    expect(screen.getAllByText('已启用').length).toBe(2);
    expect(screen.getByText('过渡中')).toBeTruthy();
    expect(screen.getByText('已停用')).toBeTruthy();
    expect(screen.getByText('已撤销')).toBeTruthy();
    expect(screen.getByText('已过期')).toBeTruthy();
    // Missing configuration shows only the stable Key ID and the missing label.
    expect(screen.getByText('记录缺失')).toBeTruthy();
    expect(screen.getByText('key-missing')).toBeTruthy();
    // The unknown row has a fixed label, no Key ID and no filter button.
    expect(screen.getByText('归属未知')).toBeTruthy();
    expect(screen.queryByText('模型身份未知')).toBeNull();
    expect(screen.getByText('应用 Key 归属未知：2 条请求，已确认租户费 0.000007 USD（已计入上方合计）')).toBeTruthy();
    // Pending fees are marked non-final; true zero and no-request stay distinct.
    expect(screen.getAllByText('（非最终，含待确认）').length).toBe(2);
    expect(screen.getByText('存在待确认记录：上述已确认合计不是最终总额。')).toBeTruthy();
    const filterButtons = screen.getAllByRole('button', { name: '按此 Key 筛选' });
    expect(filterButtons.length).toBe(7); // every determinate row, never unknown
    const unknownRow = screen.getByText('归属未知').closest('tr')!;
    expect(within(unknownRow).queryByRole('button', { name: '按此 Key 筛选' })).toBeNull();
    // No request scope is distinct from a confirmed real zero.
    usageResponder = () => json(keyReport({ items: [], totals: totals(), unknown_key: totals() }));
    fireEvent.click(screen.getByRole('button', { name: '刷新当前事实' }));
    await screen.findByText('当前筛选范围无请求，无法计算合计。');
    expect(screen.getByText('当前筛选范围无请求')).toBeTruthy();
    expect(screen.queryByText(/本范围已确认真实零费用/)).toBeNull();
  });

  it('switches grouping with the same applied conditions, keeps drafts and excludes group_by from export', async () => {
    mockExport();
    await openUsage();
    await screen.findByText('共 1 条请求');
    const modelInput = screen.getByLabelText('公共模型') as HTMLInputElement;
    fireEvent.change(modelInput, { target: { value: 'draft-model' } });
    await switchToKey();
    expect(latestQuery().get('group_by')).toBe('key');
    expect(latestQuery().get('model')).toBeNull();
    expect((screen.getByLabelText('公共模型') as HTMLInputElement).value).toBe('draft-model');

    fireEvent.click(screen.getByRole('button', { name: '筛选' }));
    await waitFor(() => expect(latestQuery().get('model')).toBe('draft-model'));
    expect(latestQuery().get('group_by')).toBe('key');
    await screen.findByText('共 2 条请求');

    fireEvent.click(screen.getByRole('button', { name: '导出当前筛选' }));
    await waitFor(() => expect(calls.some(call => call.url.startsWith('/admin/api/usage/export?'))).toBe(true));
    const exported = new URL('http://localhost' + calls.filter(call => call.url.includes('usage/export')).pop()!.url).searchParams;
    expect(exported.get('model')).toBe('draft-model');
    expect(exported.get('key')).toBeNull();
    expect(exported.get('group_by')).toBeNull();
    expect(exported.get('tenant')).toBe('tenant-alpha');

    fireEvent.click(screen.getByRole('button', { name: '按模型' }));
    await waitFor(() => expect(latestQuery().get('model')).toBe('draft-model'));
    expect(latestQuery().get('group_by')).toBeNull();
    await screen.findByText('显示alias-alpha');
  });

  it('filters from a determinate Key row and undoes to the previous applied conditions', async () => {
    usageResponder = url => {
      if (url.searchParams.get('group_by') !== 'key') return json(modelReport());
      const key = url.searchParams.get('key') ?? '';
      if (key === 'key-b') return json(keyReport({ items: [keyRow({ key_id: 'key-b', name: 'Shared Name' })], totals: totals({ requests: 1, fee_micro_usd: '5', cost_micro_usd: '1', confirmed_requests: 1 }) }));
      return json(keyReport());
    };
    await openUsage();
    await screen.findByText('共 1 条请求');
    await switchToKey();
    await screen.findByText('分组方式：按应用 Key（Key ID 为稳定归属，名称取自当前配置）。');

    const rowA = screen.getByText('key-a').closest('tr')!;
    fireEvent.click(within(rowA).getByRole('button', { name: '按此 Key 筛选' }));
    await waitFor(() => expect(latestQuery().get('key')).toBe('key-a'));
    expect(latestQuery().get('group_by')).toBe('key');
    const undo = await screen.findByRole('button', { name: '撤销按 Key 筛选' });
    expect((screen.getByLabelText('Key ID') as HTMLInputElement).value).toBe('key-a');

    // Pre-existing Key condition: row filter replaces it, undo restores it.
    fireEvent.change(screen.getByLabelText('Key ID'), { target: { value: 'old-key' } });
    fireEvent.click(screen.getByRole('button', { name: '筛选' }));
    await waitFor(() => expect(latestQuery().get('key')).toBe('old-key'));
    expect(screen.queryByRole('button', { name: '撤销按 Key 筛选' })).toBeNull();
    await screen.findByText('分组方式：按应用 Key（Key ID 为稳定归属，名称取自当前配置）。');
    const rowB = screen.getByText('key-b').closest('tr')!;
    fireEvent.click(within(rowB).getByRole('button', { name: '按此 Key 筛选' }));
    await waitFor(() => expect(latestQuery().get('key')).toBe('key-b'));
    fireEvent.click(await screen.findByRole('button', { name: '撤销按 Key 筛选' }));
    await waitFor(() => expect(latestQuery().get('key')).toBe('old-key'));
    expect(latestQuery().get('group_by')).toBe('key');
    await screen.findByText('分组方式：按应用 Key（Key ID 为稳定归属，名称取自当前配置）。');

    // Applying then undo restores the exact pre-click filters.
    const againB = screen.getByText('key-b').closest('tr')!;
    fireEvent.click(within(againB).getByRole('button', { name: '按此 Key 筛选' }));
    await waitFor(() => expect(latestQuery().get('key')).toBe('key-b'));
    const restoredUndo = await screen.findByRole('button', { name: '撤销按 Key 筛选' });
    fireEvent.click(restoredUndo);
    await waitFor(() => expect(latestQuery().get('key')).toBe('old-key'));
    expect(screen.queryByRole('button', { name: '撤销按 Key 筛选' })).toBeNull();

    // Clearing filters drops the applied key and keeps the grouping dimension.
    fireEvent.click(screen.getByRole('button', { name: '清除筛选' }));
    await waitFor(() => expect(latestQuery().get('key')).toBeNull());
    expect(latestQuery().get('group_by')).toBe('key');
    expect((screen.getByLabelText('Key ID') as HTMLInputElement).value).toBe('');
    expect(undo).toBeTruthy();
  });

  it('clears old results on failure, recovers on retry and keeps undo usable after a failed row filter', async () => {
    let failKeyFilter = true;
    usageResponder = url => {
      if (url.searchParams.get('group_by') !== 'key') return json(modelReport());
      const key = url.searchParams.get('key') ?? '';
      if (key === 'key-b' && failKeyFilter) return json({ error: { code: 'storage_unavailable' } }, 503);
      if (key === 'key-b') return json(keyReport({ items: [keyRow({ key_id: 'key-b', name: 'Shared Name' })], totals: totals({ requests: 1, fee_micro_usd: '5', cost_micro_usd: '1', confirmed_requests: 1 }) }));
      return json(keyReport());
    };
    await openUsage();
    await screen.findByText('共 1 条请求');
    expect(summaryText()).toContain('共 1 条请求');
    await switchToKey();
    await screen.findByText('分组方式：按应用 Key（Key ID 为稳定归属，名称取自当前配置）。');

    const rowB = screen.getByText('key-b').closest('tr')!;
    fireEvent.click(within(rowB).getByRole('button', { name: '按此 Key 筛选' }));
    await screen.findByText(/读取失败：存储暂时不可用/);
    // Old totals and rows are not presented as the current scope result.
    expect(screen.queryByLabelText('筛选范围费用合计')).toBeNull();
    expect(screen.queryByText('Shared Name')).toBeNull();
    // Undo stays available outside the error area and restores grouping results.
    const undo = screen.getByRole('button', { name: '撤销按 Key 筛选' });
    expect(undo.closest('.error')).toBeNull();
    fireEvent.click(undo);
    await waitFor(() => expect(latestQuery().get('key')).toBeNull());
    await screen.findByText('分组方式：按应用 Key（Key ID 为稳定归属，名称取自当前配置）。');

    failKeyFilter = false;
    const freshRowB = screen.getByText('key-b').closest('tr')!;
    fireEvent.click(within(freshRowB).getByRole('button', { name: '按此 Key 筛选' }));
    await waitFor(() => expect(latestQuery().get('key')).toBe('key-b'));
    await screen.findByText('共 1 条请求');
  });

  it('discards a late response from the previous grouping dimension', async () => {
    let releaseKey: (() => void) | null = null;
    usageResponder = url => {
      if (url.searchParams.get('group_by') !== 'key') return json(modelReport());
      return new Promise<Response>(resolve => {
        releaseKey = () => resolve(json(keyReport({ items: [keyRow({ key_id: 'key-late', name: 'Late Key' })], totals: totals({ requests: 1, fee_micro_usd: '5', cost_micro_usd: '1', confirmed_requests: 1 }) })));
      });
    };
    await openUsage();
    await screen.findByText('共 1 条请求');
    fireEvent.click(screen.getByRole('button', { name: '按应用 Key' }));
    await waitFor(() => expect(latestQuery().get('group_by')).toBe('key'));
    // While the key request is pending the previous model rows are not shown.
    expect(screen.queryByText('显示alias-alpha')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '按模型' }));
    await waitFor(() => expect(latestQuery().get('group_by')).toBeNull());
    await screen.findByText('显示alias-alpha');
    expect(releaseKey).toBeTruthy();
    releaseKey!();
    await new Promise(resolve => setTimeout(resolve, 20));
    // The late key response must not overwrite the newer model selection.
    expect(screen.getByText('显示alias-alpha')).toBeTruthy();
    expect(screen.queryByText('Late Key')).toBeNull();
  });

  it('resets the grouping and undo on tenant switch and treats malformed responses as read failures', async () => {
    usageResponder = url => {
      if (url.searchParams.get('tenant') === 'tenant-beta') return json(modelReport([modelRow('alias-beta')]));
      if (url.searchParams.get('group_by') === 'key') {
        if (url.searchParams.get('key')) return json(keyReport({ items: [keyRow({ key_id: 'key-a' })] }));
        return json(keyReport());
      }
      return json(modelReport());
    };
    await openUsage();
    await screen.findByText('显示alias-alpha');
    await switchToKey();
    await screen.findByText('分组方式：按应用 Key（Key ID 为稳定归属，名称取自当前配置）。');
    const rowA = screen.getByText('key-a').closest('tr')!;
    fireEvent.click(within(rowA).getByRole('button', { name: '按此 Key 筛选' }));
    await screen.findByRole('button', { name: '撤销按 Key 筛选' });

    fireEvent.change(screen.getByLabelText('当前租户'), { target: { value: 'tenant-beta' } });
    await waitFor(() => expect(latestQuery().get('tenant')).toBe('tenant-beta'));
    expect(latestQuery().get('group_by')).toBeNull();
    expect(latestQuery().get('key')).toBeNull();
    await screen.findByText('显示alias-beta');
    expect(screen.queryByRole('button', { name: '撤销按 Key 筛选' })).toBeNull();

    // A key response missing required item totals is a failed read, not an empty table.
    usageResponder = () => json(keyReport({ items: [keyRow({ key_id: 'key-bad', pending_requests: undefined })] }));
    fireEvent.click(screen.getByRole('button', { name: '按应用 Key' }));
    await screen.findByText(/读取失败：用量分组字段缺失/);
    expect(screen.queryByText('key-bad')).toBeNull();
    expect(screen.queryByLabelText('筛选范围费用合计')).toBeNull();
  });
});
