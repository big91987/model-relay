import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderApp } from './app-harness';

// Offline coverage for the tenants page name search: partial case-insensitive
// and Chinese matching, trimming, original order, search-only empty copy with
// direct clearing, no extra requests, and no change to the selected tenant,
// member/invitation tables or role-scoped actions.

function summary(owners: string[]) {
  return {
    period: '2026-12',
    owners,
    member_count: 1,
    models: ['model-one'],
    key_count: 1,
    usage: { fee_micro_usd: '0', reserved_micro_usd: '0', pending: 0 },
    limits: { budget_micro_usd: null, hard: false },
    platform_limits: { budget_micro_usd: null },
  };
}

const tenants = [
  { id: 'tenant-alpha', name: 'Alpha Studio', active: true, role: 'administrator', summary: summary(['owner-mark']) },
  { id: 'tenant-beta', name: 'Beta 客户', active: true, role: 'developer', summary: summary(['other-owner']) },
  { id: 'tenant-gamma', name: '星河科技', active: true, role: 'developer', summary: summary(['third-owner']) },
  { id: 'tenant-delta', name: 'alpha Labs', active: true, role: 'developer', summary: summary(['fourth-owner']) },
];

const membersByTenant: Record<string, any[]> = {
  'tenant-alpha': [
    { id: 'member-1', account: 'owner@example.test', role: 'administrator' },
    { id: 'member-2', account: 'dev@example.test', role: 'developer' },
  ],
};
const invitationsByTenant: Record<string, any[]> = {
  'tenant-alpha': [
    { id: 'invite-1', account: 'invitee@example.test', role: 'developer', expires_at: '2026-12-01T00:00:00Z', state: 'pending' },
  ],
};

type Call = { method: string; url: string };
let calls: Call[] = [];
let sessionUser = { id: 'user-admin', account: 'admin@example.test', platform: true };
let visibleTenants: any[] = tenants;

function json(value: unknown, status = 200): Response {
  return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
}

function handle(url: URL): Response {
  const path = url.pathname;
  if (path === '/healthz') return json({ version: 'test', storage_schema: 3 });
  if (path === '/admin/api/session') {
    return json({ user: sessionUser, csrf: 'csrf', expires_at: '2099-01-01T00:00:00Z' });
  }
  if (path === '/admin/api/tenants') return json(visibleTenants);
  const members = /^\/admin\/api\/tenants\/([^/]+)\/members$/.exec(path);
  if (members) return json(membersByTenant[members[1]] ?? []);
  const invitations = /^\/admin\/api\/tenants\/([^/]+)\/invitations$/.exec(path);
  if (invitations) return json(invitationsByTenant[invitations[1]] ?? []);
  return json({ error: { code: 'not_found' } }, 404);
}

beforeEach(() => {
  calls = [];
  visibleTenants = tenants;
  sessionUser = { id: 'user-admin', account: 'admin@example.test', platform: true };
  vi.stubGlobal('fetch', vi.fn(async (input: any, init: any = {}) => {
    const raw = typeof input === 'string' ? input : String(input.url ?? input);
    const url = new URL(raw, 'http://localhost');
    calls.push({ method: init.method ?? 'GET', url: url.pathname + url.search });
    return handle(url);
  }));
  window.history.replaceState(null, '', '/admin');
  window.location.hash = '#/tenants?tenant=tenant-alpha';
});

afterEach(() => {
  vi.unstubAllGlobals();
});

function adminCalls(): string[] {
  return calls.filter(call => call.url.startsWith('/admin/api/')).map(call => `${call.method} ${call.url}`);
}

function findTable(header: string, exclude?: string): HTMLElement | undefined {
  return screen.getAllByRole('table').find(table => (
    within(table).queryByRole('columnheader', { name: header })
    && (!exclude || !within(table).queryByRole('columnheader', { name: exclude }))
  ));
}

function rowsOf(header: string, exclude?: string): string[][] {
  const table = findTable(header, exclude);
  if (!table) return [];
  return within(table)
    .getAllByRole('row')
    .slice(1)
    .map(row => within(row).getAllByRole('cell').map(cell => cell.textContent ?? ''));
}

function tenantNames(): string[] {
  const table = findTable('租户');
  if (!table) return [];
  return within(table)
    .getAllByRole('row')
    .slice(1)
    .map(row => within(row).getAllByRole('cell')[0].textContent ?? '');
}

function memberRows(): string[][] {
  return rowsOf('账号', '到期');
}

function invitationRows(): string[][] {
  return rowsOf('到期');
}

function searchInput(): HTMLInputElement {
  return screen.getByLabelText('按名称搜索租户') as HTMLInputElement;
}

function clearSearch(): HTMLButtonElement {
  return screen.getByRole('button', { name: '清除搜索' }) as HTMLButtonElement;
}

function searchCountText(): string {
  const region = screen.getByRole('search');
  return within(region).getByText(/^匹配 \d+ \/ \d+ 个租户$/).textContent ?? '';
}

function expectCount(x: number, y: number) {
  expect(searchCountText()).toBe(`匹配 ${x} / ${y} 个租户`);
}

async function openTenants() {
  renderApp();
  expect(await screen.findByText('Alpha Studio')).toBeInTheDocument();
  await screen.findByText('当前租户成员');
  await screen.findByText('owner@example.test');
  await screen.findByText('invitee@example.test');
}

describe('tenants name search', () => {
  it('matches part of the name, ignoring case and surrounding spaces, while preserving order', async () => {
    await openTenants();
    expect(tenantNames()).toEqual(['Alpha Studio', 'Beta 客户', '星河科技', 'alpha Labs']);
    expectCount(4, 4);

    fireEvent.change(searchInput(), { target: { value: '  ALPHA  ' } });
    expect(tenantNames()).toEqual(['Alpha Studio', 'alpha Labs']);
    expectCount(2, 4);

    fireEvent.change(searchInput(), { target: { value: '客户' } });
    expect(tenantNames()).toEqual(['Beta 客户']);
    expectCount(1, 4);

    fireEvent.change(searchInput(), { target: { value: '星' } });
    expect(tenantNames()).toEqual(['星河科技']);
    expectCount(1, 4);

    fireEvent.change(searchInput(), { target: { value: 'studio' } });
    expect(tenantNames()).toEqual(['Alpha Studio']);
    expectCount(1, 4);
  });

  it('shows the match and visible total counts as non-interactive search region text', async () => {
    await openTenants();
    const before = adminCalls();
    const region = screen.getByRole('search');
    const count = within(region).getByText('匹配 4 / 4 个租户');
    expect(count.tagName).toBe('SPAN');
    expect(count.closest('button')).toBeNull();
    expect(count.closest('label')).toBeNull();
    expect(count.getAttribute('tabindex')).toBeNull();
    // Search controls keep their accessible names and roles.
    expect(searchInput()).toBe(within(region).getByRole('searchbox', { name: '按名称搜索租户' }));
    expect(clearSearch()).toBe(within(region).getByRole('button', { name: '清除搜索' }));

    fireEvent.change(searchInput(), { target: { value: 'ALPHA' } });
    expectCount(2, 4);
    fireEvent.change(searchInput(), { target: { value: '' } });
    expectCount(4, 4);
    expect(adminCalls()).toEqual(before);
  });

  it('matches only tenant names, not other row fields or ids', async () => {
    await openTenants();
    // "owner-mark" is visible in the owner column and "tenant-beta" is the id,
    // but neither is a tenant name.
    fireEvent.change(searchInput(), { target: { value: 'owner-mark' } });
    expect(screen.queryAllByRole('table')).toHaveLength(2);
    expect(screen.getByText('没有名称匹配的租户，可修改关键词或清除搜索')).toBeInTheDocument();
    expectCount(0, 4);

    fireEvent.change(searchInput(), { target: { value: 'tenant-beta' } });
    expect(screen.getByText('没有名称匹配的租户，可修改关键词或清除搜索')).toBeInTheDocument();
    expectCount(0, 4);
  });

  it('shows a clear search empty state and restores the full list via clear or whitespace', async () => {
    await openTenants();
    const before = adminCalls();

    fireEvent.change(searchInput(), { target: { value: 'no-such-tenant' } });
    expect(screen.getByText('没有名称匹配的租户，可修改关键词或清除搜索')).toBeInTheDocument();
    expect(tenantNames()).toEqual([]);
    expectCount(0, 4);
    expect(clearSearch()).toBeEnabled();

    fireEvent.click(clearSearch());
    expect(searchInput().value).toBe('');
    expect(tenantNames()).toEqual(['Alpha Studio', 'Beta 客户', '星河科技', 'alpha Labs']);
    expectCount(4, 4);

    fireEvent.change(searchInput(), { target: { value: '   ' } });
    expect(tenantNames()).toEqual(['Alpha Studio', 'Beta 客户', '星河科技', 'alpha Labs']);
    expect(screen.queryByText('没有名称匹配的租户，可修改关键词或清除搜索')).toBeNull();
    expectCount(4, 4);

    fireEvent.change(searchInput(), { target: { value: 'Beta' } });
    expect(tenantNames()).toEqual(['Beta 客户']);
    expectCount(1, 4);
    fireEvent.change(searchInput(), { target: { value: '' } });
    expect(tenantNames()).toEqual(['Alpha Studio', 'Beta 客户', '星河科技', 'alpha Labs']);
    expectCount(4, 4);

    // Filtering and clearing stay local: no tenant or member reloads.
    expect(adminCalls()).toEqual(before);
  });

  it('keeps the selected tenant, member and invitation tables and permissions unchanged', async () => {
    await openTenants();
    const membersBefore = memberRows();
    const invitationsBefore = invitationRows();
    const before = adminCalls();
    const select = screen.getByLabelText('当前租户') as HTMLSelectElement;
    expect(select.value).toBe('tenant-alpha');
    expect(membersBefore).toEqual([
      ['owner@example.test', '租户管理员', '改角色移除'],
      ['dev@example.test', '开发者', '改角色移除'],
    ]);
    expect(screen.getByRole('button', { name: '创建租户' })).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: '暂停 / 恢复' }).length).toBe(4);

    fireEvent.change(searchInput(), { target: { value: '星河' } });
    expect(tenantNames()).toEqual(['星河科技']);
    expectCount(1, 4);
    expect(memberRows()).toEqual(membersBefore);
    expect(invitationRows()).toEqual(invitationsBefore);
    expect(select.value).toBe('tenant-alpha');
    expect(document.getElementById('page-title')?.textContent).toBe('租户与成员');

    fireEvent.change(searchInput(), { target: { value: 'missing' } });
    expectCount(0, 4);
    expect(memberRows()).toEqual(membersBefore);
    expect(invitationRows()).toEqual(invitationsBefore);
    expect(select.value).toBe('tenant-alpha');
    expect(screen.getByRole('button', { name: '邀请成员' })).toBeInTheDocument();

    fireEvent.click(clearSearch());
    expectCount(4, 4);
    expect(memberRows()).toEqual(membersBefore);
    expect(invitationRows()).toEqual(invitationsBefore);
    expect(select.value).toBe('tenant-alpha');
    expect(adminCalls()).toEqual(before);

    // The member table keeps its own generic search and is independent.
    const memberSearch = screen.getAllByLabelText('搜索当前列表')[0];
    fireEvent.change(memberSearch, { target: { value: 'dev@example.test' } });
    expect(screen.queryByText('owner@example.test')).toBeNull();
    expect(screen.getByText('dev@example.test')).toBeInTheDocument();
    expect(tenantNames()).toEqual(['Alpha Studio', 'Beta 客户', '星河科技', 'alpha Labs']);
    expectCount(4, 4);
  });

  it('keeps row actions tied to the filtered tenant', async () => {
    await openTenants();
    fireEvent.change(searchInput(), { target: { value: 'labs' } });
    expect(tenantNames()).toEqual(['alpha Labs']);
    expectCount(1, 4);
    const tenantTable = findTable('租户')!;
    const row = within(tenantTable).getByText('alpha Labs').closest('tr')!;
    fireEvent.click(within(row).getByRole('button', { name: '选择' }));
    await waitFor(() => expect((screen.getByLabelText('当前租户') as HTMLSelectElement).value).toBe('tenant-delta'));
    expect(window.location.hash).toContain('tenant=tenant-delta');
    expect(document.getElementById('page-title')?.textContent).toBe('租户与成员');
  });

  it('keeps the default empty table when no tenant is visible', async () => {
    visibleTenants = [];
    window.location.hash = '#/tenants';
    renderApp();
    expect(await screen.findByText('当前范围暂无数据')).toBeInTheDocument();
    expect(screen.queryByLabelText('按名称搜索租户')).toBeNull();
    expect(screen.queryByRole('search')).toBeNull();
    expect(screen.queryByText(/匹配 \d+ \/ \d+ 个租户/)).toBeNull();
    expect(screen.queryByText('没有名称匹配的租户，可修改关键词或清除搜索')).toBeNull();
  });

  it('does not widen a role-scoped visible tenant list or grant actions', async () => {
    sessionUser = { id: 'user-dev', account: 'dev-scope@example.test', platform: false };
    visibleTenants = [
      { id: 'tenant-scope-one', name: 'Scoped One', active: true, role: 'developer' },
      { id: 'tenant-scope-two', name: 'Scoped Two', active: true, role: 'developer' },
    ];
    window.location.hash = '#/tenants';
    renderApp();
    expect(await screen.findByText('Scoped One')).toBeInTheDocument();
    // Wait for the page's own data read to finish: the tenant selector in the
    // shell already lists "Scoped One", so the name alone can resolve before
    // the tenants table and search region have rendered.
    expect(await screen.findByRole('search')).toBeInTheDocument();
    expect(screen.getByLabelText('当前租户')).toHaveValue('tenant-scope-one');
    expectCount(2, 2);
    expect(screen.queryByRole('button', { name: '创建租户' })).toBeNull();
    expect(screen.queryByRole('button', { name: '暂停 / 恢复' })).toBeNull();
    expect(screen.queryByText('当前租户成员')).toBeNull();
    const before = adminCalls();

    fireEvent.change(searchInput(), { target: { value: 'two' } });
    expect(tenantNames()).toEqual(['Scoped Two']);
    expectCount(1, 2);
    // Only the server-visible tenants are reachable; no unauthorized tenant.
    fireEvent.change(searchInput(), { target: { value: 'Alpha' } });
    expect(screen.getByText('没有名称匹配的租户，可修改关键词或清除搜索')).toBeInTheDocument();
    expectCount(0, 2);
    expect(adminCalls()).toEqual(before);
  });
});
