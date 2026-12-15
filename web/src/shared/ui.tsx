import { useContext, useEffect, useState, type ReactNode } from 'react';
import { ConsoleContext, useConsole } from './context';
import { COPY } from './copy';
import { isStale } from './errors';
import { enumLabel, money, TECHNICAL_FIELDS } from './format';
import { THEME_MODES, THEME_MODE_LABELS, type ThemeMode } from './theme';

// A presentational control: the shell owns theme state, while native radios
// keep keyboard and screen-reader semantics and the selected label doubles as
// a non-colour indication of the current mode.
export function ThemePicker({
  mode,
  onChange,
  className = '',
}: {
  mode: ThemeMode;
  onChange: (mode: ThemeMode) => void;
  className?: string;
}) {
  return (
    <div className={className ? `theme-picker ${className}` : 'theme-picker'} role="radiogroup" aria-label="主题">
      {THEME_MODES.map(value => (
        <label key={value} className={`theme-option${value === mode ? ' selected' : ''}`}>
          <input type="radio" name="theme-mode" value={value} checked={value === mode} onChange={() => onChange(value)} />
          <span>{THEME_MODE_LABELS[value]}</span>
        </label>
      ))}
    </div>
  );
}

export function TechnicalValue({ value }: { value: any }) {
  if (value === '') return <span>—</span>;
  const text = value === null || value === undefined ? '未知' : String(value);
  return (
    <span className="technical-value" tabIndex={0} role="region" aria-label={text} aria-description="完整值，可横向滚动查看">
      {text}
    </span>
  );
}

export interface Column {
  label: string;
  render: (row: any) => ReactNode;
}

export function col(label: string, field: string, format?: (value: any, row: any) => ReactNode): Column {
  return {
    label,
    render: row => {
      const value = row?.[field];
      if (format) return format(value, row);
      if (TECHNICAL_FIELDS.includes(field)) return <TechnicalValue value={value} />;
      return enumLabel(field, value, row);
    },
  };
}

export function ActionButton({ label, onClick, disabled }: { label: string; onClick: () => void | Promise<void>; disabled?: boolean }) {
  const console = useConsole();
  return (
    <button
      type="button"
      disabled={disabled}
      onClick={async () => {
        try {
          await onClick();
        } catch (error) {
          if (isStale(error)) return;
          console.notice(`操作失败：${error instanceof Error ? error.message : String(error)}`);
        }
      }}
    >
      {label}
    </button>
  );
}

export function Actions({ handlers }: { handlers: Array<[string, () => void | Promise<void>]> }) {
  return (
    <div className="actions">
      {handlers.map(([label, handler]) => (
        <ActionButton key={label} label={label} onClick={handler} />
      ))}
    </div>
  );
}

function Rows({ columns, values }: { columns: Column[]; values: any[] }) {
  return (
    <div className="table-wrap" tabIndex={0} role="region" aria-label="数据表，可横向滚动查看完整列">
      <table>
        <thead>
          <tr>
            {columns.map(column => (
              <th key={column.label}>{column.label}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {values.map((row, index) => (
            <tr key={index}>
              {columns.map(column => {
                const output = column.render(row);
                return <td key={column.label}>{output === null || output === undefined ? '未知' : output}</td>;
              })}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// DataTable keeps the existing table semantics: a client search over the
// current list, groups of 25 rows, and a focusable horizontally scrollable
// container. Search never invents rows that the server did not return.
// `empty` lets a page explain a server-side zero match (for example an exact
// Request ID query); when it is omitted the default copy is unchanged, and a
// miss of the in-table client search keeps that default copy as before.
export function DataTable({ columns, values, filtered = false, empty = '当前范围暂无数据' }: { columns: Column[]; values: any[]; filtered?: boolean; empty?: string }) {
  const [query, setQuery] = useState('');
  const [group, setGroup] = useState(1);
  if (!filtered && values.length) {
    const needle = query.trim().toLocaleLowerCase();
    const visible = needle ? values.filter(value => JSON.stringify(value).toLocaleLowerCase().includes(needle)) : values;
    return (
      <div>
        <input
          type="search"
          placeholder="搜索当前列表"
          aria-label="搜索当前列表"
          value={query}
          onChange={event => {
            setQuery(event.target.value);
            setGroup(1);
          }}
        />
        <DataTable columns={columns} values={visible} filtered />
      </div>
    );
  }
  if (!values.length) return <div className="empty">{empty}</div>;
  if (values.length > 25) {
    const pages = Math.max(1, Math.ceil(values.length / 25));
    const current = Math.min(group, pages);
    const slice = values.slice((current - 1) * 25, current * 25);
    return (
      <div>
        <Rows columns={columns} values={slice} />
        <div className="toolbar">
          <button type="button" disabled={current === 1} onClick={() => setGroup(current - 1)}>
            上一组
          </button>
          <span>{`第${current}组 · 共${values.length}项`}</span>
          <button type="button" disabled={current * 25 >= values.length} onClick={() => setGroup(current + 1)}>
            下一组
          </button>
        </div>
      </div>
    );
  }
  return <Rows columns={columns} values={values} />;
}

const FACT_LABELS: Record<string, string> = {
  id: '安全标识',
  name: '名称',
  application: '应用',
  alias: '公共模型',
  url: '基础地址',
  enabled: '启用',
  state: '状态',
  operation_type: '操作类型',
  usage_unit: '计量单位',
  revision: '版本',
  expires_at: '期限',
  created_at: '创建时间',
  tenant_id: '租户标识',
  key_id: '应用Key标识',
  model: '模型',
  prices: '价格版本',
  bounds: '上界依据',
  candidates: '路由候选',
  ordinal: '尝试序号',
  error_code: '原因代码',
  input_tokens: '输入Token',
  output_tokens: '输出Token',
  prompt_tokens: '原始上游输入Token',
  completion_tokens: '原始上游输出Token',
  total_tokens: '原始上游总Token',
  confirmed_input_tokens: '已确认计费输入Token',
  confirmed_output_tokens: '已确认计费输出Token',
  cost: '供应商成本（微美元）',
  fee: '租户费用（微美元）',
  charge_entries: '追加计费明细',
  price_snapshots: '受理价格快照',
  historical_price_evidence: '历史依据',
  request_attempts: '调用尝试',
  attempts: '调用尝试',
  cost_input_rate: '供应商输入成本（微美元 / 百万Token）',
  cost_output_rate: '供应商输出成本（微美元 / 百万Token）',
  tenant_input_rate: '租户输入价格（微美元 / 百万Token）',
  tenant_output_rate: '租户输出价格（微美元 / 百万Token）',
  pending: '待确认尝试',
  period: 'UTC周期',
  reason: '原因',
  evidence: '依据引用',
  routing_strategy: '路由策略',
  routing_decisions: '当时选择依据',
  latency_observations: '本次延迟观测',
  strategy: '路由策略',
  metric_name: '测量口径',
  sample_state: '观测状态',
  sample_count: '近期成功样本数',
  ewma_ms: 'EWMA毫秒',
  measured_at: '实际测量时间',
  age_ms: '选择时样本年龄ms',
  ttl_seconds: '测量有效期秒',
  selection_reason: '选择原因',
  sample_acceptance: '采纳状态',
  latency_ms: '本次起始延迟ms',
  evaluated_at: '评估时间（不续期）',
  generation: '配置代次',
  exploration_sequence: '探索选择序号',
  exploration_bound: '稳定候选探索上界（选择次数）',
  algorithm: '算法版本',
  source_kind: '来源类型',
  role: '角色',
  hint: '安全标识',
  check: '当前配置核验',
  execution_revision: '执行配置版本',
  applicable: '适用于当前配置',
  started_at: '开始时间',
  finished_at: '结束时间',
  duration_ms: '耗时ms',
  upstream_status: '上游HTTP状态',
  remote_model: '远端模型名',
  upstream_id: '服务ID',
  priority: '候选优先级',
  weight: '候选权重',
  protocol: '协议',
  stream: 'SSE流式',
  retired: '已退役',
};

function FactValue({ value, fieldName = '', record = {} }: { value: any; fieldName?: string; record?: Record<string, any> }): any {
  if (value === null || value === undefined) return <span>未知</span>;
  if (typeof value !== 'object') {
    const text = typeof value === 'boolean' ? (value ? '是' : '否') : enumLabel(fieldName, value, record);
    return TECHNICAL_FIELDS.includes(fieldName) ? <TechnicalValue value={text} /> : <span>{String(text)}</span>;
  }
  if (Array.isArray(value)) {
    return (
      <ol>
        {value.length ? value.map((item, index) => <li key={index}><FactValue value={item} /></li>) : <li>暂无记录</li>}
      </ol>
    );
  }
  return (
    <dl>
      {Object.entries(value).map(([name, item]) => (
        <div key={name}>
          <dt>{FACT_LABELS[name] ?? name}</dt>
          <dd><FactValue value={item} fieldName={name} record={value} /></dd>
        </div>
      ))}
    </dl>
  );
}

export function FactTree({ value }: { value: any }) {
  return <FactValue value={value} />;
}

export function LimitSummary({ report }: { report: any }) {
  if (!report?.limits || !report?.usage) return <FactTree value={report} />;
  const limits = report.limits;
  const usage = report.usage;
  const rows = [
    ['本周期次数', 'calls', usage.calls],
    ['每分钟请求 RPM', 'rpm', usage.rpm],
    ['每分钟收费Token TPM（含预留）', 'tpm', usage.tpm],
    ['当前在途请求', 'concurrency', usage.concurrency],
    ['费用预算（USD）', 'budget_micro_usd', BigInt(usage.fee_micro_usd) + BigInt(usage.reserved_micro_usd)],
  ].map(([name, field, used]: any[]) => {
    const monetary = field === 'budget_micro_usd';
    const limit = limits[field];
    // An explicit null means "not limited"; a missing field is unknown and
    // must never read as unlimited. The in-flight cap keeps its own wording so
    // it stays distinct from the other dimensions.
    const unsetLabel = field === 'concurrency' ? '不限' : '无限';
    const missing = limit === undefined;
    const remaining = missing || limit === null ? null : BigInt(limit) - BigInt(used);
    const platform = report.platform_limits?.[field];
    return {
      name,
      limit: missing ? '未知' : limit === null ? unsetLabel : monetary ? money(limit) : limit,
      used: monetary ? money(used) : String(used),
      remaining: missing ? '未知' : remaining === null ? unsetLabel : monetary ? money(remaining) : String(remaining),
      platform: platform === null || platform === undefined ? '未设置' : monetary ? money(platform) : platform,
    };
  });
  const inFlightLimit = limits.concurrency === null ? '不限' : limits.concurrency === undefined ? '未知' : String(limits.concurrency);
  const inFlightUsage = usage.concurrency === undefined ? '未知' : String(usage.concurrency);
  return (
    <div>
      <p>{`${report.period} UTC · ${limits.hard ? '硬费用准入（可信上界必需）' : '软预算（超额告警，仍允许调用）'} · 在途请求上限 ${inFlightLimit} / 当前在途 ${inFlightUsage}`}</p>
      <DataTable
        columns={[col('独立维度', 'name'), col('有效上限', 'limit'), col('已用 / 含预留', 'used'), col('剩余', 'remaining'), col('平台上界', 'platform')]}
        values={rows}
      />
      <p>{`已确认费用 ${money(usage.fee_micro_usd)} · 未决费用预留 ${money(usage.reserved_micro_usd)} · ${usage.pending} 个待确认尝试；未知金额不是零。`}</p>
      {report.soft_budget_exceeded ? <p className="error">软预算已超额，请核对费用或调整预算。</p> : null}
    </div>
  );
}

export function AsyncBody<T>({ state, children }: { state: { data?: T; error?: Error; loading: boolean; retry: () => void }; children: (data: T) => ReactNode }) {
  const console = useContext(ConsoleContext);
  if (state.error) {
    return (
      <div>
        <div className="error">{COPY.readFailed(state.error.message)}</div>
        <button type="button" onClick={state.retry}>{COPY.retry}</button>
      </div>
    );
  }
  // An acknowledged write re-reads the current scope; until that read settles
  // the previous rows are not current facts and must not stay on screen.
  if (state.loading || state.data === undefined || console?.readbackPending) return <p>{COPY.loading}</p>;
  return <>{children(state.data)}</>;
}

// Quick ranges reuse the same UTC second-precision format as the filter
// inputs and backend time parsing. The end is captured once per click and the
// start is an exact elapsed span, so local time zones and DST never shift the
// difference.
const QUICK_RANGES: Array<[string, number]> = [
  ['最近 1 小时', 3600 * 1000],
  ['最近 24 小时', 24 * 3600 * 1000],
  ['最近 7 天', 7 * 24 * 3600 * 1000],
];

function utcSecond(date: Date): string {
  return date.toISOString().slice(0, 19) + 'Z';
}

export function FilterForm({ children, onApplied }: { children?: ReactNode; onApplied?: () => void }) {
  const console = useConsole();
  const fields: Array<[string, string]> = [
    ['model', '公共模型'],
    ['key', 'Key ID'],
    ['state', '终态'],
    ['request_id', 'Request ID'],
    ['from', '起始UTC时间'],
    ['to', '截止UTC时间'],
  ];
  const [values, setValues] = useState<Record<string, string>>({ ...console.filters });
  // Applied conditions can change without a page remount (clear, row filter,
  // navigation from another page); the form draft follows the new scope.
  useEffect(() => {
    setValues({ ...console.filters });
  }, [console.filters]);
  return (
    <form
      className="filters"
      onSubmit={event => {
        event.preventDefault();
        // Pasted filter values must not carry surrounding whitespace into an
        // exact match; a value that trims to empty counts as "not filled in".
        // Programmatic navigation writes console.filters directly and does not
        // go through this submit point.
        const trimmed: Record<string, string> = {};
        for (const [name, value] of Object.entries(values)) trimmed[name] = value.trim();
        console.setFilters(trimmed);
        onApplied?.();
      }}
    >
      {fields.map(([name, label]) => (
        <input
          key={name}
          name={name}
          placeholder={label}
          aria-label={label}
          value={values[name] ?? ''}
          onChange={event => setValues({ ...values, [name]: event.target.value })}
        />
      ))}
      <div className="filter-quick" role="group" aria-label="最近时间范围">
        {QUICK_RANGES.map(([label, span]) => (
          <button
            key={label}
            type="button"
            onClick={() => {
              // Capture the click instant once and update only the time draft;
              // other fields keep their current (untrimmed) values and no query
              // is submitted until the user presses 筛选.
              const end = new Date();
              const from = utcSecond(new Date(end.getTime() - span));
              const to = utcSecond(end);
              setValues(prev => ({ ...prev, from, to }));
            }}
          >
            {label}
          </button>
        ))}
      </div>
      <button type="submit">筛选</button>
      {children}
    </form>
  );
}
