import { useState } from 'react';
import { useConsole } from '../shared/context';
import { enumLabel, money } from '../shared/format';
import { usePageAction } from '../shared/usePageAction';
import { usePageData } from '../shared/usePageData';
import { Actions, AsyncBody, col, DataTable } from '../shared/ui';

function normalizeTenantQuery(query: string): string {
  return query.trim().toLocaleLowerCase();
}

// Name-only local filter: keeps the server-returned visible tenant order and
// never decides visibility or fetches another tenant set.
function filterTenantsByName(tenants: any[], query: string): any[] {
  const needle = normalizeTenantQuery(query);
  if (!needle) return tenants;
  return tenants.filter(row => String(row?.name ?? '').toLocaleLowerCase().includes(needle));
}

function tenantBudget(summary: any): string {
  if (!summary) return '需租户管理员权限';
  return `${summary.period} · 已确认 ${money(summary.usage.fee_micro_usd)} / 预留 ${money(summary.usage.reserved_micro_usd)} / 上限 ${summary.limits.budget_micro_usd === null || summary.limits.budget_micro_usd === undefined ? '无限' : money(summary.limits.budget_micro_usd)} · ${summary.limits.hard ? '硬预算' : '软预算'} · 待确认 ${summary.usage.pending} · 平台上界 ${summary.platform_limits?.budget_micro_usd === null || summary.platform_limits?.budget_micro_usd === undefined ? '未设置' : money(summary.platform_limits.budget_micro_usd)}`;
}

export function TenantsPage() {
  const c = useConsole();
  const [tenantQuery, setTenantQuery] = useState('');
  usePageAction(c.user.platform ? '创建租户' : null, () => {
    c.edit({
      title: '创建租户',
      fields: [{ name: 'name', label: '租户名称', required: true }],
      submit: values => c.api.request('tenants', 'POST', values),
    });
  });
  const state = usePageData(async () => {
    const tenants = await c.collection('tenants');
    const role = c.role();
    if (c.tenant && role === 'administrator') {
      const [members, invitations] = await Promise.all([c.collection(c.tenantPath('members')), c.collection(c.tenantPath('invitations'))]);
      return { tenants, members, invitations };
    }
    return { tenants, members: null, invitations: null };
  });
  return (
    <AsyncBody state={state}>
      {({ tenants, members, invitations }) => {
        const needle = normalizeTenantQuery(tenantQuery);
        const visibleTenants = filterTenantsByName(tenants, tenantQuery);
        return (
        <section>
          {tenants.length > 0 ? (
            <div className="tenant-search" role="search">
              <input
                type="search"
                aria-label="按名称搜索租户"
                placeholder="按名称搜索租户"
                value={tenantQuery}
                onChange={event => setTenantQuery(event.target.value)}
              />
              <button type="button" disabled={!tenantQuery} onClick={() => setTenantQuery('')}>清除搜索</button>
              <span className="tenant-search-count">
                {`匹配 ${visibleTenants.length} / ${tenants.length} 个租户`}
              </span>
            </div>
          ) : null}
          <DataTable
            key={needle}
            columns={[
              col('租户', 'name'),
              col('状态', 'active', value => (value ? '活跃' : '暂停')),
              col('人员资格', 'role', value => (value === null || value === undefined ? '平台管理员' : enumLabel('role', value))),
              { label: '负责人', render: row => (row.summary ? row.summary.owners.join('、') || '尚无有效租户管理员' : '需租户管理员权限') },
              { label: '成员数', render: row => row.summary?.member_count ?? '受限' },
              { label: '授权模型', render: row => (row.summary ? row.summary.models.join('、') || '无授权' : '受限') },
              { label: '应用Key数（含撤销历史）', render: row => row.summary?.key_count ?? '受限' },
              { label: '预算 / 已用', render: row => tenantBudget(row.summary) },
              {
                label: '操作',
                render: row => {
                  const handlers: Array<[string, () => void | Promise<void>]> = [
                    ['选择', () => { c.selectTenant(row.id); }],
                    ['应用Key', () => { c.selectTenant(row.id); c.navigate('keys'); }],
                  ];
                  if (row.summary) {
                    handlers.push(['预算详情', () => { c.selectTenant(row.id); c.navigate('limits'); }], ['模型授权', () => { c.selectTenant(row.id); c.navigate('models'); }]);
                  }
                  if (c.user.platform) {
                    handlers.push(['暂停 / 恢复', () => {
                      c.edit({
                        title: '确认租户状态',
                        fields: [{ name: 'active', label: '启用新调用', type: 'checkbox', value: !row.active }],
                        submit: values => c.api.request(`tenants/${row.id}`, 'PATCH', values),
                      });
                    }]);
                  }
                  return <Actions handlers={handlers} />;
                },
              },
            ]}
            values={visibleTenants}
            filtered
            empty={tenants.length > 0 ? '没有名称匹配的租户，可修改关键词或清除搜索' : undefined}
          />
          {members && invitations ? (
            <>
              <h2>当前租户成员</h2>
              <button
                type="button"
                onClick={() => {
                  c.edit({
                    title: '邀请成员',
                    fields: [
                      { name: 'account', label: '邮箱账号', type: 'email', required: true },
                      {
                        name: 'role',
                        label: '角色',
                        options: [
                          { value: 'administrator', label: '租户管理员' },
                          { value: 'developer', label: '开发者' },
                          { value: 'finance', label: '财务观察者' },
                        ],
                        value: 'developer',
                      },
                      { name: 'hours', label: '有效小时（1–168）', type: 'number', min: 1, max: 168, value: 24 },
                    ],
                    submit: values => c.api.request(c.tenantPath('invitations'), 'POST', { ...values, hours: Number(values.hours) }),
                  });
                }}
              >
                邀请成员
              </button>
              <DataTable
                columns={[
                  col('账号', 'account'),
                  col('角色', 'role'),
                  {
                    label: '操作',
                    render: row => (
                      <Actions
                        handlers={[
                          ['改角色', () => {
                            c.edit({
                              title: '修改成员角色',
                              fields: [{ name: 'role', label: '角色', options: ['administrator', 'developer', 'finance'].map(value => ({ value, label: enumLabel('role', value) })), value: row.role }],
                              submit: values => c.api.request(`${c.tenantPath('members')}/${row.id}`, 'PATCH', values),
                            });
                          }],
                          ['移除', () => {
                            c.edit({
                              title: '移除成员，应用Key不会自动撤销',
                              fields: [],
                              submit: () => c.api.request(`${c.tenantPath('members')}/${row.id}`, 'DELETE', {}),
                            });
                          }],
                        ]}
                      />
                    ),
                  },
                ]}
                values={members}
              />
              <h2>邀请记录（未发送邮件）</h2>
              <DataTable
                columns={[
                  col('账号', 'account'),
                  col('角色', 'role'),
                  col('到期', 'expires_at'),
                  col('状态', 'state'),
                  {
                    label: '操作',
                    render: row => row.state === 'pending' ? (
                      <button type="button" onClick={() => {
                        c.edit({
                          title: '撤销邀请',
                          fields: [],
                          submit: () => c.api.request(`${c.tenantPath('invitations')}/${row.id}/revoke`, 'POST', {}),
                        });
                      }}>撤销邀请</button>
                    ) : '—',
                  },
                ]}
                values={invitations}
              />
            </>
          ) : null}
        </section>
        );
      }}
    </AsyncBody>
  );
}
