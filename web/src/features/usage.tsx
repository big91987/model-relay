import { useConsole } from '../shared/context';
import { money } from '../shared/format';
import { usePageAction } from '../shared/usePageAction';
import { usePageData } from '../shared/usePageData';
import { AsyncBody, col, DataTable, FilterForm } from '../shared/ui';
import { exportData } from './editors';

const TOTALS_FIELDS = [
  'requests',
  'fee_micro_usd',
  'cost_micro_usd',
  'reserved_micro_usd',
  'pending',
  'confirmed_requests',
  'pending_requests',
  'not_charged_requests',
  'zero_fee_requests',
];

// A missing totals field means an incompatible deployment, not an empty
// amount: never guess zero for finance data.
function hasTotals(totals: any): boolean {
  return Boolean(totals) && TOTALS_FIELDS.every(name => totals[name] !== undefined && totals[name] !== null);
}

function text(value: any): string {
  return value === null || value === undefined ? '' : String(value);
}

// UsageSummary renders the whole filtered scope, not the visible alias group.
// It reads one server-provided totals object, so the client table's grouping,
// search and pagination cannot change the amounts above it.
function UsageSummary({ report, tenantName }: { report: any; tenantName: string }) {
  const c = useConsole();
  if (!hasTotals(report?.totals)) {
    return (
      <div className="card" aria-label="筛选范围费用合计">
        <h2>筛选范围费用合计</h2>
        <p className="error">读取失败：用量合计缺失。</p>
      </div>
    );
  }
  const totals = report.totals;
  const requests = Number(totals.requests);
  const applied = report.applied_time ?? {};
  const from = text(applied.from || c.filters.from);
  const to = text(applied.to || c.filters.to);
  const scope = [`租户：${c.tenant ? tenantName || c.tenant : '全部租户'}`];
  for (const [field, label] of [
    ['model', '公共模型'],
    ['key', 'Key ID'],
    ['state', '终态'],
    ['request_id', 'Request ID'],
  ] as Array<[string, string]>) {
    const value = text(c.filters[field]).trim();
    if (value) scope.push(`${label}：${value}`);
  }
  return (
    <div className="card" aria-label="筛选范围费用合计">
      <h2>筛选范围费用合计</h2>
      <p>{`时间口径：UTC，起止均包含 · 起始 ${from || '未设置'} · 截止 ${to || '未设置'}`}</p>
      <p>{scope.join(' · ')}</p>
      {requests === 0 ? (
        <p>当前筛选范围无请求，无法计算合计。</p>
      ) : (
        <>
          <p>{`共 ${requests} 条请求`}</p>
          <p>{`已确认租户费合计 ${money(totals.fee_micro_usd)}`}</p>
          <p>{`已确认供应商成本合计 ${money(totals.cost_micro_usd)}`}</p>
          <p>{`保守预留（非实际费用）${money(totals.reserved_micro_usd)}`}</p>
          <p>{`已定稿 ${totals.confirmed_requests} · 待确认/未知 ${totals.pending_requests} · 未计费 ${totals.not_charged_requests}`}</p>
          <p>{`其中真实零费用 ${totals.zero_fee_requests} 条`}</p>
          {Number(totals.pending_requests) > 0 ? <p>存在待确认记录：上述已确认合计不是最终总额。</p> : null}
          {Number(totals.pending_requests) === 0 && text(totals.fee_micro_usd) === '0' ? <p>本范围已确认真实零费用。</p> : null}
        </>
      )}
    </div>
  );
}

export function UsagePage() {
  const c = useConsole();
  const query = new URLSearchParams(c.filters).toString();
  usePageAction('导出当前筛选', () => exportData(c, `usage/export?${query}`));
  const state = usePageData(async () => ({ values: await c.api.request(c.scoped(`usage?${query}`)) }));
  const tenantName = c.tenants.find(value => value.id === c.tenant)?.name ?? '';
  return (
    <section>
      {/* The filter form stays outside AsyncBody: a failed read (for example an
          invalid time filter) replaces only the result area, so the operator
          can correct the value and resubmit instead of losing the filter. */}
      <FilterForm />
      <AsyncBody state={state}>
        {({ values }) => (
          <>
            <UsageSummary report={values} tenantName={tenantName} />
            <DataTable
              empty="当前筛选范围无请求"
              columns={[
                col('模型', 'alias'),
                col('请求', 'requests'),
                col('已确认输入Tokens', 'confirmed_input_tokens'),
                col('已确认输出Tokens', 'confirmed_output_tokens'),
                col('已确认租户费', 'fee_micro_usd', value => money(value)),
                col('已确认供应商成本', 'cost_micro_usd', value => money(value)),
                col('待确认', 'pending'),
                col('保守预留', 'reserved_micro_usd', value => money(value)),
              ]}
              values={values.items ?? values.data ?? values}
            />
          </>
        )}
      </AsyncBody>
    </section>
  );
}
