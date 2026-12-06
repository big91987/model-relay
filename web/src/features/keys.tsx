import { useConsole } from '../shared/context';
import { keyAvailabilityText, money } from '../shared/format';
import { usePageAction } from '../shared/usePageAction';
import { usePageData } from '../shared/usePageData';
import { Actions, AsyncBody, col, DataTable, FactTree, LimitSummary } from '../shared/ui';
import { editorAction, keyEditor } from './editors';

export function KeysPage() {
  const c = useConsole();
  const administrator = c.role() === 'administrator';
  usePageAction(administrator ? '创建Key' : null, () => editorAction(c, () => keyEditor(c)));
  const state = usePageData(async () => {
    if (!c.tenant) return { values: [] };
    const values = await c.collection(c.tenantPath('keys'));
    await Promise.all(values.map(async key => {
      key.resources = await c.api.request(`${c.tenantPath('keys')}/${key.id}/limits`);
    }));
    return { values };
  });
  if (!c.tenant) return <div className="empty">请先选择一个租户；跨租户全局数据仅平台管理员可读取。</div>;
  return (
    <AsyncBody state={state}>
      {({ values }) => (
        <section>
          <DataTable
            columns={[
              col('名称', 'name'),
              col('应用', 'application'),
              col('安全标识', 'hint'),
              col('模型授权', 'models', value => (Array.isArray(value) ? value.join('、') || '无授权' : '未知')),
              { label: '状态', render: row => <span data-key-availability={typeof row.availability === 'string' ? row.availability : 'unknown'}>{keyAvailabilityText(row)}</span> },
              {
                label: '在途请求（当前 / 上限）',
                render: row => {
                  // Only an explicit null is "not limited"; a missing field is
                  // unknown and must never render as unlimited (or undefined).
                  const usage = row.resources.usage.concurrency;
                  const cap = row.resources.limits.concurrency;
                  const current = usage === undefined || usage === null ? '未知' : String(usage);
                  const limit = cap === null ? '不限' : cap === undefined ? '未知' : String(cap);
                  return `${current} / ${limit}`;
                },
              },
              col('期限', 'expires_at', value => value ?? '无限'),
              { label: '费用已用 / 预留 / 上限', render: row => `${money(row.resources.usage.fee_micro_usd)} / ${money(row.resources.usage.reserved_micro_usd)} / ${row.resources.limits.budget_micro_usd === null || row.resources.limits.budget_micro_usd === undefined ? '无限' : money(row.resources.limits.budget_micro_usd)}` },
              {
                label: '操作',
                render: row => {
                  const handlers: Array<[string, () => void | Promise<void>]> = [
                    ['详情', () => c.detail('Key元数据（无秘密）', <FactTree value={row} />)],
                    ['额度 / 用量', async () => c.detail('应用独立资源与使用量', <LimitSummary report={await c.api.request(`${c.tenantPath('keys')}/${row.id}/limits`)} />)],
                    ['历史', () => {
                      c.setFilters({ key: row.id });
                      c.navigate('records');
                    }],
                  ];
                  if (administrator) {
                    handlers.push(
                      ['编辑', () => editorAction(c, () => keyEditor(c, row))],
                      ['轮换', () => {
                        c.edit({
                          title: '轮换（共享额度与历史）',
                          fields: [{
                            name: 'transition_hours',
                            label: '旧代际过渡',
                            options: [
                              { value: '0', label: '立即失效' },
                              { value: '1', label: '1小时' },
                              { value: '24', label: '24小时' },
                            ],
                            value: '0',
                          }],
                          submit: (values, operation) => c.api.request(`${c.tenantPath('keys')}/${row.id}/rotations`, 'POST', { transition_hours: Number(values.transition_hours), expected_revision: row.revision }, operation),
                        });
                      }],
                      ['结束过渡', () => {
                        c.edit({
                          title: '提前撤销旧代际',
                          fields: [],
                          submit: (values, operation) => c.api.request(`${c.tenantPath('keys')}/${row.id}/retire-previous`, 'POST', { expected_revision: row.revision }, operation),
                        });
                      }],
                      ['撤销', () => {
                        c.edit({
                          title: '永久撤销应用Key',
                          fields: [],
                          submit: (values, operation) => c.api.request(`${c.tenantPath('keys')}/${row.id}/revoke`, 'POST', { expected_revision: row.revision }, operation),
                        });
                      }],
                    );
                  }
                  return <Actions handlers={handlers} />;
                },
              },
            ]}
            values={values}
          />
        </section>
      )}
    </AsyncBody>
  );
}
