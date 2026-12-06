import { useConsole } from '../shared/context';
import { money } from '../shared/format';
import { usePageData } from '../shared/usePageData';
import { Actions, AsyncBody, col, DataTable, FactTree, LimitSummary } from '../shared/ui';
import { exportData } from '../requests';
import { editorAction, priceEditor } from './editors';

// A bill is addressed by two different server route shapes and both are
// correct. Listing and closing a period live under the tenant
// (`tenants/{tenant}/bills`, built with c.tenantPath). An existing bill —
// detail, correction and export — is addressed by its own id and the server
// resolves the tenant from the bill row before re-checking the caller's role
// there; it does not read a tenant query parameter on this route. Keep every
// bill-id path on this single helper so the shapes cannot drift apart in a
// later edit, and never rebuild them from c.tenantPath, which would hit the
// list route and ignore the id.
function billPath(billID: string, suffix = ''): string {
  return `bills/${encodeURIComponent(billID)}${suffix}`;
}

export function BillingPage() {
  const c = useConsole();
  const state = usePageData(async () => {
    const models = await c.collection(c.scoped('catalog'));
    const bills = c.tenant ? await c.collection(c.tenantPath('bills')) : [];
    return { models, bills };
  });
  return (
    <AsyncBody state={state}>
      {({ models, bills }) => (
        <section>
          <h2>模型价格（USD测试价）</h2>
          <DataTable
            columns={[
              col('模型', 'alias'),
              col('能力类型', 'kind', value => (value === 'speech' ? '语音合成' : value === 'video' ? '视频生成' : value === 'embeddings' ? '文本向量' : '对话')),
              col('租户输入 USD/百万Token', 'tenant_input_rate', (value, row) => (row.kind === 'speech' ? '不适用' : money(value))),
              col('租户输出 USD/百万Token', 'tenant_output_rate', (value, row) => (row.kind === 'speech' ? '不适用' : money(value))),
              col('租户字符价 USD/百万字符', 'tenant_character_rate', (value, row) => (row.kind === 'speech' ? money(value) : '不适用')),
              {
                label: '操作',
                render: row => c.user.platform ? (
                  <Actions
                    handlers={[
                      ['版本', async () => c.detail('历史价格版本', <FactTree value={await c.api.request(`models/${encodeURIComponent(row.alias)}/prices`)} />)],
                      ['发布新价', () => editorAction(c, () => priceEditor(c, row.alias))],
                    ]}
                  />
                ) : '价格随授权目录展示',
              },
            ]}
            values={models}
          />
          {c.tenant ? (
            <>
              <h2>租户周期账单 · 外部支付未接通</h2>
              <DataTable
                columns={[
                  col('周期', 'period'),
                  col('原 / 已确认费用', 'fee_micro_usd', value => money(value)),
                  col('成本', 'cost_micro_usd', value => money(value)),
                  col('待确认', 'pending'),
                  {
                    label: '操作',
                    render: row => row.bill_id ? (
                      <Actions
                        handlers={[
                          ['详情 / 更正', async () => {
                            const value = await c.api.request(billPath(row.bill_id));
                            const extra = [{ label: '导出周期完整账单', onClick: () => exportData(c, billPath(row.bill_id, '/export')) }];
                            if (c.user.platform) {
                              extra.push({
                                label: '追加更正',
                                onClick: () => {
                                  c.closeDetail();
                                  c.edit({
                                    title: '追加账单更正',
                                    fields: [
                                      { name: 'amount_micro_usd', label: '有符号更正金额（微美元）', type: 'number', required: true },
                                      { name: 'adjustment_period', label: '开放调整周期（UTC月）', value: new Date().toISOString().slice(0, 7) },
                                      { name: 'reason', label: '原因', required: true },
                                    ],
                                    submit: (values, operation) => c.api.request(billPath(row.bill_id, '/corrections'), 'POST', { ...values, amount_micro_usd: Number(values.amount_micro_usd) }, operation),
                                  });
                                },
                              });
                            }
                            c.detail('已结账，原金额不可覆写（调整仅计入各调整周期一次）', <LimitSummary report={value} />, extra);
                          }],
                        ]}
                      />
                    ) : c.user.platform ? (
                      <button type="button" onClick={() => {
                        c.edit({
                          title: '结束且无待确认才可结账',
                          fields: [],
                          submit: (values, operation) => c.api.request(c.tenantPath('bills'), 'POST', { period: row.period }, operation),
                        });
                      }}>结账</button>
                    ) : null,
                  },
                ]}
                values={bills}
              />
            </>
          ) : null}
        </section>
      )}
    </AsyncBody>
  );
}
