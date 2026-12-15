import { useState } from 'react';
import { useConsole } from '../shared/context';
import { keyAvailabilityText, money } from '../shared/format';
import { usePageAction } from '../shared/usePageAction';
import { usePageData } from '../shared/usePageData';
import { AsyncBody, col, DataTable, FilterForm, TechnicalValue } from '../shared/ui';
import { exportData } from '../requests';

// Usage analysis owns its presentation dimension and the one-step row-filter
// undo snapshot as page state. The shell remounts the page on identity changes
// (page, tenant, revision), which resets both; filter submissions stay inside
// the mounted page so the grouping dimension survives them.
type UsageGroup = 'model' | 'key';

interface UsageKeyUndo {
  previousFilters: Record<string, string>;
  appliedKey: string;
}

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

// The stable identity state is a server contract; the page never infers it
// from the current alias or a missing field.
function statusLabel(status: string): string {
  switch (status) {
    case 'active':
      return '启用中';
    case 'disabled':
      return '已停用';
    case 'missing':
      return '记录缺失（已删除）';
    case 'unknown':
      return '模型身份未知';
    default:
      return '';
  }
}

function modelCell(value: any, row: any) {
  const alias = text(row?.alias);
  const display = text(value) || alias || '未知';
  const status = statusLabel(text(row?.model_status));
  // names is the request-time display-name history; the current name is shown
  // as the row identity, so only the other names remain as history.
  const history = Array.isArray(row?.names)
    ? row.names.map((name: any) => text(name)).filter((name: string) => name && name !== display)
    : [];
  return (
    <div>
      <div>{display}</div>
      {status ? (
        <div>
          <small>{status}</small>
        </div>
      ) : null}
      {history.length ? (
        <div>
          <small>{`历史名称：${history.join('、')}`}</small>
        </div>
      ) : null}
    </div>
  );
}

// Key rows publish only the server's safe identity fields. An unknown row has
// no name or Key ID and a missing-configuration row shows only the fixed
// missing label next to its stable Key ID; the page never invents either from
// history or another configuration row.
function keyNameCell(_value: any, row: any) {
  const status = text(row?.key_status);
  const name = text(row?.name);
  if (status === 'unknown') {
    return (
      <div>
        <div data-key-status={status}>{keyAvailabilityText({ availability: status })}</div>
      </div>
    );
  }
  if (status === 'missing') {
    return (
      <div>
        <div data-key-status={status}>{keyAvailabilityText({ availability: status })}</div>
      </div>
    );
  }
  return (
    <div>
      <div>{name || '—'}</div>
      {status ? (
        <div>
          <small data-key-status={status}>{keyAvailabilityText({ availability: status })}</small>
        </div>
      ) : null}
    </div>
  );
}

function feeCell(value: any, row: any) {
  const pending = Number(row?.pending_requests ?? 0);
  return (
    <span>
      {money(value)}
      {pending > 0 ? <small>（非最终，含待确认）</small> : null}
    </span>
  );
}

// UsageSummary renders the whole filtered scope, not the visible alias group.
// It reads one server-provided totals object, so the client table's grouping,
// search and pagination cannot change the amounts above it.
function UsageSummary({ report, tenantName, groupBy }: { report: any; tenantName: string; groupBy: UsageGroup }) {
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
  const unknown = (groupBy === 'key' ? report.unknown_key : report.unknown_identity) ?? {};
  const unknownRequests = Number(unknown.requests ?? 0);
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
      {groupBy === 'key' ? <p>分组方式：按应用 Key（Key ID 为稳定归属，名称取自当前配置）。</p> : null}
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
          {unknownRequests > 0 ? (
            <p>
              {`${groupBy === 'key' ? '应用 Key 归属未知' : '模型身份未知'}：${unknownRequests} 条请求，已确认租户费 ${money(unknown.fee_micro_usd)}（已计入上方合计）`}
            </p>
          ) : null}
        </>
      )}
    </div>
  );
}

// "Applied" follows the query state, not the form's unsubmitted draft: any
// condition that survives trim() is actually in use by the totals and export.
function appliedFilters(filters: Record<string, string>) {
  return Object.entries(filters).filter(([, value]) => (value ?? '').trim() !== '');
}

// A missing or malformed response shape is a failed read, never an empty
// table: finance must not see a zero breakdown when the server contract broke.
function validateUsage(report: any, groupBy: UsageGroup): any {
  if (!report || typeof report !== 'object') throw new Error('用量响应格式无效');
  if (!hasTotals(report.totals)) throw new Error('用量合计缺失');
  if (!Array.isArray(report.items)) throw new Error('用量分组缺失');
  if (groupBy === 'key') {
    if (!hasTotals(report.unknown_key)) throw new Error('用量合计缺失');
    for (const item of report.items) {
      if (
        !item ||
        typeof item !== 'object' ||
        typeof item.key_id !== 'string' ||
        typeof item.name !== 'string' ||
        typeof item.key_status !== 'string' ||
        !hasTotals(item)
      ) {
        throw new Error('用量分组字段缺失');
      }
    }
  }
  return report;
}

export function UsagePage() {
  const c = useConsole();
  const [groupBy, setGroupBy] = useState<UsageGroup>('model');
  const [usageKeyUndo, setUsageKeyUndo] = useState<UsageKeyUndo | null>(null);
  const hasFilters = appliedFilters(c.filters).length > 0;
  // The applied filters are the one query scope for both dimensions and for
  // the request-level export; group_by is presentation only and never enters
  // the export URL.
  const appliedQuery = new URLSearchParams(c.filters).toString();
  const queryParams = new URLSearchParams(c.filters);
  if (groupBy === 'key') queryParams.set('group_by', 'key');
  const query = queryParams.toString();
  usePageAction('导出当前筛选', () => exportData(c, `usage/export?${appliedQuery}`));
  const state = usePageData(
    async () => ({ values: validateUsage(await c.api.request(c.scoped(`usage?${query}`)), groupBy) }),
    `${groupBy}|${query}`,
  );
  const tenantName = c.tenants.find(value => value.id === c.tenant)?.name ?? '';
  const appliedKey = text(c.filters.key).trim();
  const undo = usageKeyUndo && usageKeyUndo.appliedKey === appliedKey ? usageKeyUndo : null;
  const clearUndo = () => setUsageKeyUndo(null);
  const applyKeyFilter = (keyID: string) => {
    // Clicking the row that already matches the applied Key keeps the original
    // pre-filter snapshot instead of overwriting it with itself.
    setUsageKeyUndo(existing => {
      const preserving = existing !== null && existing.appliedKey === keyID && (c.filters.key ?? '') === keyID;
      return preserving ? existing : { previousFilters: { ...c.filters }, appliedKey: keyID };
    });
    c.setFilters({ ...c.filters, key: keyID });
  };
  const undoKeyFilter = () => {
    if (!usageKeyUndo) return;
    const previous = { ...usageKeyUndo.previousFilters };
    setUsageKeyUndo(null);
    c.setFilters(previous);
  };
  return (
    <section>
      <div className="toolbar" role="group" aria-label="分组方式">
        <button type="button" aria-pressed={groupBy === 'model'} onClick={() => setGroupBy('model')}>
          按模型
        </button>
        <button type="button" aria-pressed={groupBy === 'key'} onClick={() => setGroupBy('key')}>
          按应用 Key
        </button>
        {undo ? (
          <button type="button" onClick={undoKeyFilter}>
            撤销按 Key 筛选
          </button>
        ) : null}
      </div>
      {/* The filter form stays outside AsyncBody: a failed read (for example an
          invalid time filter) replaces only the result area, so the operator
          can correct the value and resubmit instead of losing the filter. */}
      <FilterForm onApplied={clearUndo}>
        {hasFilters ? (
          <button
            type="button"
            onClick={() => {
              clearUndo();
              c.setFilters({});
            }}
          >
            清除筛选
          </button>
        ) : null}
      </FilterForm>
      <AsyncBody state={state}>
        {({ values }) =>
          groupBy === 'key' ? (
            <>
              <UsageSummary report={values} tenantName={tenantName} groupBy="key" />
              <DataTable
                empty="当前筛选范围无请求"
                columns={[
                  col('名称', 'name', keyNameCell),
                  col('稳定标识', 'key_id', value => <TechnicalValue value={value} />),
                  col('请求', 'requests'),
                  col('已确认租户费', 'fee_micro_usd', feeCell),
                  col('待确认请求数', 'pending_requests'),
                  col('保守预留', 'reserved_micro_usd', value => money(value)),
                  col('已定稿', 'confirmed_requests'),
                  col('未计费', 'not_charged_requests'),
                  col('真实零费用', 'zero_fee_requests'),
                  col('操作', 'key_id', (_value, row) => {
                    const keyID = text(row?.key_id);
                    if (!keyID || text(row?.key_status) === 'unknown') return <span>—</span>;
                    return (
                      <button type="button" onClick={() => applyKeyFilter(keyID)}>
                        按此 Key 筛选
                      </button>
                    );
                  }),
                ]}
                values={values.items}
              />
            </>
          ) : (
            <>
              <UsageSummary report={values} tenantName={tenantName} groupBy="model" />
              <DataTable
                empty="当前筛选范围无请求"
                columns={[
                  col('模型', 'display_name', modelCell),
                  col('稳定标识', 'model_id', value => <TechnicalValue value={value} />),
                  col('请求', 'requests'),
                  col('已确认输入Tokens', 'confirmed_input_tokens'),
                  col('已确认输出Tokens', 'confirmed_output_tokens'),
                  col('已确认租户费', 'fee_micro_usd', feeCell),
                  col('已确认供应商成本', 'cost_micro_usd', value => money(value)),
                  col('待确认', 'pending'),
                  col('保守预留', 'reserved_micro_usd', value => money(value)),
                  col('已定稿', 'confirmed_requests'),
                  col('待确认/未知', 'pending_requests'),
                  col('未计费', 'not_charged_requests'),
                  col('真实零费用', 'zero_fee_requests'),
                ]}
                values={values.items}
              />
            </>
          )
        }
      </AsyncBody>
    </section>
  );
}
