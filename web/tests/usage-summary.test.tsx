import { fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderApp } from './app-harness';

// Offline reproduction of the usage page's scope-wide fee total: the summary is
// the server's whole filtered scope and must not change when the client table
// pages or searches. These cases also pin the empty/real-zero/pending split,
// the form-outside-error recovery, and tenant switching.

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

function group(alias: string, requests = 1) {
  return {
    alias,
    requests,
    pending: 0,
    reserved_micro_usd: '0',
    fee_micro_usd: '3',
    cost_micro_usd: '1',
    confirmed_input_tokens: 1,
    confirmed_output_tokens: 1,
  };
}

type Call = { url: string };

let calls: Call[] = [];
let usageByTenant: Record<string, (url: URL) => Response> = {};

function json(value: unknown, status = 200): Response {
  return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
}

function handle(url: URL): Response {
  const path = url.pathname;
  if (path === '/healthz') return json({ version: 'test', storage_schema: 6 });
  if (path === '/admin/api/session') {
    return json({ user: { id: 'user-owner', account: 'owner@example.test', platform: false }, csrf: 'csrf', expires_at: '2099-01-01T00:00:00Z' });
  }
  if (path === '/admin/api/tenants') return json(tenants);
  if (path === '/admin/api/usage') {
    const tenant = url.searchParams.get('tenant') ?? '';
    const respond = usageByTenant[tenant];
    if (respond) return respond(url);
    return json({ items: [], totals: totals(), applied_time: { from: '', to: '' }, currency: 'USD', unknown_is_not_zero: true });
  }
  return json({ error: { code: 'not_found' } }, 404);
}

beforeEach(() => {
  calls = [];
  usageByTenant = {
    'tenant-alpha': () => json({ items: [group('alias-alpha')], totals: totals({ requests: 1, fee_micro_usd: '3', cost_micro_usd: '1', confirmed_requests: 1 }), applied_time: { from: '', to: '' }, currency: 'USD', unknown_is_not_zero: true }),
    'tenant-beta': () => json({ items: [group('alias-beta')], totals: totals({ requests: 1, fee_micro_usd: '9', cost_micro_usd: '2', confirmed_requests: 1 }), applied_time: { from: '', to: '' }, currency: 'USD', unknown_is_not_zero: true }),
  };
  vi.stubGlobal('fetch', vi.fn(async (input: any, init: any = {}) => {
    const raw = typeof input === 'string' ? input : String(input.url ?? input);
    const url = new URL(raw, 'http://localhost');
    calls.push({ url: url.pathname + url.search });
    return handle(url);
  }));
  window.history.replaceState(null, '', '/admin');
  window.location.hash = '';
});

afterEach(() => {
  vi.unstubAllGlobals();
});

async function openUsage() {
  renderApp();
  await screen.findByRole('button', { name: '用量分析' });
  fireEvent.click(screen.getByRole('button', { name: '用量分析' }));
  await waitFor(() => expect(document.getElementById('page-title')?.textContent).toBe('用量分析'));
  await screen.findByLabelText('起始UTC时间');
}

function summaryText(): string {
  return document.querySelector('[aria-label="筛选范围费用合计"]')?.textContent ?? '';
}

describe('usage scope totals', () => {
  it('renders the whole filtered scope with distinguishable fee states', async () => {
    usageByTenant['tenant-alpha'] = () =>
      json({
        items: [group('alias-alpha', 3)],
        totals: totals({
          requests: 3,
          fee_micro_usd: '28',
          cost_micro_usd: '8',
          reserved_micro_usd: '48',
          pending: 1,
          confirmed_requests: 1,
          pending_requests: 1,
          not_charged_requests: 1,
          zero_fee_requests: 2,
        }),
        applied_time: { from: '2026-09-01T00:00:00Z', to: '2026-09-01T23:59:59Z' },
        currency: 'USD',
        unknown_is_not_zero: true,
      });
    await openUsage();
    await screen.findByText('共 3 条请求');
    expect(screen.getByText('时间口径：UTC，起止均包含 · 起始 2026-09-01T00:00:00Z · 截止 2026-09-01T23:59:59Z')).toBeTruthy();
    expect(screen.getByText('已确认租户费合计 0.000028 USD')).toBeTruthy();
    expect(screen.getByText('已确认供应商成本合计 0.000008 USD')).toBeTruthy();
    expect(screen.getByText('保守预留（非实际费用）0.000048 USD')).toBeTruthy();
    expect(screen.getByText('已定稿 1 · 待确认/未知 1 · 未计费 1')).toBeTruthy();
    expect(screen.getByText('其中真实零费用 2 条')).toBeTruthy();
    expect(screen.getByText('存在待确认记录：上述已确认合计不是最终总额。')).toBeTruthy();
    expect(screen.getByText(/租户：Journey Alpha/)).toBeTruthy();
  });

  it('keeps the same totals while paging and searching 26 alias groups', async () => {
    const groups = Array.from({ length: 26 }, (_, index) => group(`alias-${String(index + 1).padStart(2, '0')}`));
    usageByTenant['tenant-alpha'] = () =>
      json({ items: groups, totals: totals({ requests: 26, fee_micro_usd: '78', cost_micro_usd: '26', confirmed_requests: 26 }), applied_time: { from: '', to: '' }, currency: 'USD', unknown_is_not_zero: true });
    await openUsage();
    await screen.findByText('共 26 条请求');
    const before = summaryText();
    expect(document.getElementById('content')?.textContent).toContain('第1组 · 共26项');
    fireEvent.click(screen.getByRole('button', { name: '下一组' }));
    await screen.findByText('第2组 · 共26项');
    expect(summaryText()).toBe(before);
    fireEvent.change(screen.getByLabelText('搜索当前列表'), { target: { value: 'alias-26' } });
    await screen.findByText('alias-26');
    expect(screen.queryByText('alias-01')).toBeNull();
    expect(summaryText()).toBe(before);
    fireEvent.change(screen.getByLabelText('搜索当前列表'), { target: { value: '' } });
    await screen.findByText(/共26项/);
    expect(summaryText()).toBe(before);
    expect(screen.getByText('共 26 条请求')).toBeTruthy();
  });

  it('separates a scope with no requests from a confirmed zero total', async () => {
    usageByTenant['tenant-alpha'] = () =>
      json({ items: [], totals: totals(), applied_time: { from: '2026-09-01T00:00:00Z', to: '' }, currency: 'USD', unknown_is_not_zero: true });
    await openUsage();
    await screen.findByText('当前筛选范围无请求，无法计算合计。');
    expect(screen.getByText('当前筛选范围无请求')).toBeTruthy();
    expect(screen.queryByText(/0\.000000 USD/)).toBeNull();

    usageByTenant['tenant-alpha'] = () =>
      json({
        items: [group('alias-zero', 2)],
        totals: totals({ requests: 2, confirmed_requests: 2, zero_fee_requests: 2 }),
        applied_time: { from: '', to: '' },
        currency: 'USD',
        unknown_is_not_zero: true,
      });
    // Re-render from the shell: a reload remounts the page and reads again.
    fireEvent.click(screen.getByRole('button', { name: '刷新当前事实' }));
    await screen.findByText('共 2 条请求');
    expect(screen.getByText('本范围已确认真实零费用。')).toBeTruthy();
    expect(screen.getByText('已确认租户费合计 0.000000 USD')).toBeTruthy();
  });

  it('keeps the filter editable after an invalid time and recovers on retry', async () => {
    usageByTenant['tenant-alpha'] = () => json({ error: { code: 'invalid_time_filter' } }, 400);
    await openUsage();
    await screen.findByText(/读取失败：时间筛选无效/);
    const from = screen.getByLabelText('起始UTC时间') as HTMLInputElement;
    expect(from.value).toBe('');
    fireEvent.change(from, { target: { value: 'not-a-time' } });
    fireEvent.click(screen.getByRole('button', { name: '筛选' }));
    await screen.findByText(/读取失败：时间筛选无效/);
    expect((screen.getByLabelText('起始UTC时间') as HTMLInputElement).value).toBe('not-a-time');
    expect(calls.some(call => call.url.includes('from=not-a-time'))).toBe(true);
    // Applied conditions (including an invalid-time error) expose the usage
    // clear action outside the error area.
    const clear = await screen.findByRole('button', { name: '清除筛选' });
    expect(clear.closest('.error')).toBeNull();

    usageByTenant['tenant-alpha'] = url =>
      json({
        items: [group('alias-alpha')],
        totals: totals({ requests: 1, fee_micro_usd: '3', confirmed_requests: 1 }),
        applied_time: { from: url.searchParams.get('from') ?? '', to: url.searchParams.get('to') ?? '' },
        currency: 'USD',
        unknown_is_not_zero: true,
      });
    fireEvent.change(screen.getByLabelText('起始UTC时间'), { target: { value: '2026-09-01T00:00:00Z' } });
    fireEvent.click(screen.getByRole('button', { name: '筛选' }));
    await screen.findByText('共 1 条请求');
    expect(screen.getByText('时间口径：UTC，起止均包含 · 起始 2026-09-01T00:00:00Z · 截止 未设置')).toBeTruthy();
    expect(screen.getByRole('button', { name: '清除筛选' })).toBeInTheDocument();

    // Clearing drops the applied time condition and returns to unfiltered.
    fireEvent.click(screen.getByRole('button', { name: '清除筛选' }));
    await waitFor(() => {
      const latest = calls.filter(call => call.url.startsWith('/admin/api/usage?')).pop();
      expect(latest).toBeTruthy();
      expect(new URL('http://localhost' + latest!.url).searchParams.get('from')).toBeNull();
    });
    await screen.findByText('时间口径：UTC，起止均包含 · 起始 未设置 · 截止 未设置');
    expect(screen.queryByRole('button', { name: '清除筛选' })).toBeNull();
    expect((screen.getByLabelText('起始UTC时间') as HTMLInputElement).value).toBe('');
  });

  it('renders stable model identity rows, history and the unknown group', async () => {
    const identity = (overrides: Record<string, any> = {}) => ({
      alias: 'alias-active',
      model_id: 'mdl_000000000000000000000001',
      display_name: 'Shared Name',
      model_status: 'active',
      names: ['Shared Name'],
      aliases: ['alias-active'],
      requests: 1,
      pending: 0,
      reserved_micro_usd: '0',
      fee_micro_usd: '5',
      cost_micro_usd: '1',
      confirmed_input_tokens: 1,
      confirmed_output_tokens: 1,
      confirmed_requests: 1,
      pending_requests: 0,
      not_charged_requests: 0,
      zero_fee_requests: 0,
      ...overrides,
    });
    usageByTenant['tenant-alpha'] = () =>
      json({
        items: [
          identity({ names: ['Legacy Name', 'Shared Name'], aliases: ['alias-legacy', 'alias-active'] }),
          identity({ model_id: 'mdl_000000000000000000000002', alias: 'alias-second' }),
          identity({ display_name: 'Stopped Model', model_id: 'mdl_000000000000000000000003', model_status: 'disabled' }),
          identity({ display_name: 'Gone Model', model_id: 'mdl_000000000000000000000004', model_status: 'missing', names: ['Gone Model'], aliases: ['alias-gone'] }),
          identity({ alias: '', model_id: '', display_name: '模型身份未知', model_status: 'unknown', names: [], aliases: [], fee_micro_usd: '7', pending_requests: 1, confirmed_requests: 0 }),
        ],
        totals: totals({ requests: 5, fee_micro_usd: '27', cost_micro_usd: '5', confirmed_requests: 4, pending_requests: 1 }),
        unknown_identity: {
          requests: 1,
          fee_micro_usd: '7',
          cost_micro_usd: '1',
          reserved_micro_usd: '0',
          pending: 0,
          confirmed_requests: 0,
          pending_requests: 1,
          not_charged_requests: 0,
          zero_fee_requests: 0,
        },
        applied_time: { from: '', to: '' },
        currency: 'USD',
        unknown_is_not_zero: true,
      });
    await openUsage();
    await screen.findByText('共 5 条请求');
    // Two distinct models may share a display name; the stable identity keeps
    // them separately readable.
    expect(screen.getAllByText('Shared Name').length).toBe(2);
    expect(screen.getByText('mdl_000000000000000000000001')).toBeTruthy();
    expect(screen.getByText('mdl_000000000000000000000002')).toBeTruthy();
    expect(screen.getByText('历史名称：Legacy Name')).toBeTruthy();
    expect(screen.getByText('已停用')).toBeTruthy();
    expect(screen.getByText('记录缺失（已删除）')).toBeTruthy();
    expect(screen.getAllByText('模型身份未知').length).toBeGreaterThan(0);
    expect(screen.getByText('模型身份未知：1 条请求，已确认租户费 0.000007 USD（已计入上方合计）')).toBeTruthy();
    expect(screen.getByText('（非最终，含待确认）')).toBeTruthy();
  });

  it('omits the unknown identity note when the scope has none', async () => {
    usageByTenant['tenant-alpha'] = () =>
      json({
        items: [group('alias-alpha')],
        totals: totals({ requests: 1, fee_micro_usd: '3', cost_micro_usd: '1', confirmed_requests: 1 }),
        unknown_identity: { requests: 0, fee_micro_usd: '0', cost_micro_usd: '0', reserved_micro_usd: '0', pending: 0, confirmed_requests: 0, pending_requests: 0, not_charged_requests: 0, zero_fee_requests: 0 },
        applied_time: { from: '', to: '' },
        currency: 'USD',
        unknown_is_not_zero: true,
      });
    await openUsage();
    await screen.findByText('共 1 条请求');
    expect(screen.queryByText(/模型身份未知：/)).toBeNull();
  });

  it('keeps the totals while paging and searching stable identity groups', async () => {
    const identity = (index: number) => ({
      alias: `alias-${String(index).padStart(2, '0')}`,
      model_id: `mdl_${String(index).padStart(24, '0')}`,
      display_name: `Model ${String(index).padStart(2, '0')}`,
      model_status: 'active',
      names: [`Legacy ${String(index).padStart(2, '0')}`, `Model ${String(index).padStart(2, '0')}`],
      aliases: [`alias-${String(index).padStart(2, '0')}`],
      requests: 1,
      pending: 0,
      reserved_micro_usd: '0',
      fee_micro_usd: '3',
      cost_micro_usd: '1',
      confirmed_input_tokens: 1,
      confirmed_output_tokens: 1,
      confirmed_requests: 1,
      pending_requests: 0,
      not_charged_requests: 0,
      zero_fee_requests: 0,
    });
    const items = Array.from({ length: 26 }, (_, index) => identity(index + 1));
    usageByTenant['tenant-alpha'] = () =>
      json({
        items,
        totals: totals({ requests: 26, fee_micro_usd: '78', cost_micro_usd: '26', confirmed_requests: 26 }),
        unknown_identity: { requests: 0, fee_micro_usd: '0', cost_micro_usd: '0', reserved_micro_usd: '0', pending: 0, confirmed_requests: 0, pending_requests: 0, not_charged_requests: 0, zero_fee_requests: 0 },
        applied_time: { from: '', to: '' },
        currency: 'USD',
        unknown_is_not_zero: true,
      });
    await openUsage();
    await screen.findByText('共 26 条请求');
    const before = summaryText();
    fireEvent.click(screen.getByRole('button', { name: '下一组' }));
    await screen.findByText('第2组 · 共26项');
    expect(summaryText()).toBe(before);
    // Search matches the request-time history name, not only the current one.
    fireEvent.change(screen.getByLabelText('搜索当前列表'), { target: { value: 'Legacy 26' } });
    await screen.findByText('Model 26');
    expect(screen.queryByText('Model 01')).toBeNull();
    expect(summaryText()).toBe(before);
    fireEvent.change(screen.getByLabelText('搜索当前列表'), { target: { value: 'mdl_000000000000000000000005' } });
    await screen.findByText('Model 05');
    expect(summaryText()).toBe(before);
    fireEvent.change(screen.getByLabelText('搜索当前列表'), { target: { value: '' } });
    await screen.findByText(/共26项/);
    expect(summaryText()).toBe(before);
  });

  it('drops the previous totals when the tenant changes', async () => {
    await openUsage();
    await screen.findByText('共 1 条请求');
    expect(screen.getByText('已确认租户费合计 0.000003 USD')).toBeTruthy();
    fireEvent.change(screen.getByLabelText('当前租户'), { target: { value: 'tenant-beta' } });
    await waitFor(() => expect(calls.some(call => call.url.includes('tenant=tenant-beta') && call.url.startsWith('/admin/api/usage'))).toBe(true));
    await screen.findByText('已确认租户费合计 0.000009 USD');
    expect(screen.getByText(/租户：Journey Beta/)).toBeTruthy();
    expect(screen.queryByText('已确认租户费合计 0.000003 USD')).toBeNull();
  });
});
