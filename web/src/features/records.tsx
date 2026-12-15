import { useConsole } from '../shared/context';
import { money } from '../shared/format';
import { usePageAction } from '../shared/usePageAction';
import { usePageData } from '../shared/usePageData';
import { ActionButton, AsyncBody, col, DataTable, FactTree, FilterForm } from '../shared/ui';
import { exportData, requestDetail } from '../requests';

// "Applied" follows the query state, not the form's unsubmitted draft: any
// condition that survives trim() is actually in use by the list and export.
function appliedFilters(filters: Record<string, string>) {
  return Object.entries(filters).filter(([, value]) => (value ?? '').trim() !== '');
}

export function RecordsPage() {
  const c = useConsole();
  const hasFilters = appliedFilters(c.filters).length > 0;
  usePageAction('导出筛选', () => exportData(c, `workspace/requests/export?${new URLSearchParams(c.filters)}`));
  const query = new URLSearchParams({ ...c.filters, page: String(c.pageNumber) }).toString();
  const state = usePageData(async () => {
    const report = await c.api.request(c.scoped(`workspace/requests?${query}`));
    return { report };
  }, query);
  const canAudit = c.user.platform || c.role() === 'administrator';
  return (
    <section>
      {/* The filter form lives outside AsyncBody on purpose: when a read fails
          (for example an invalid time filter returns a readable 400), AsyncBody
          replaces only the result area with the error and retry action. Keeping
          the form editable lets the user correct the value and submit again;
          stale rows stay withheld because they are rendered inside AsyncBody. */}
      <FilterForm>
        {hasFilters ? (
          <button type="button" onClick={() => c.setFilters({})}>清除筛选</button>
        ) : null}
      </FilterForm>
      <AsyncBody state={state}>
        {({ report }) => (
          <>
            <p>Token总量为原始上游响应，未知保持未知；已确认计费Token累计全部尝试及核对差额，待确认不视为零用量。CSV 的 cost_micro_usd / fee_micro_usd 为账本已确认金额（整数微美元）；fee_status=pending 时费用未定稿，fee_reserved 为保守预留。</p>
            {canAudit ? (
              <ActionButton label="管理审计" onClick={async () => {
                const audit = await c.api.request(c.scoped('audit'));
                c.detail('人员与配置审计（最近100条）', <FactTree value={audit} />);
              }} />
            ) : null}
            <RecordsTable report={report} />
            <div className="toolbar">
              <button type="button" disabled={c.pageNumber <= 1} onClick={() => c.setPageNumber(c.pageNumber - 1)}>上一页</button>
              <span>{`第${c.pageNumber}页 · ${report.total}条`}</span>
              <button type="button" disabled={c.pageNumber * report.page_size >= report.total} onClick={() => c.setPageNumber(c.pageNumber + 1)}>下一页</button>
            </div>
          </>
        )}
      </AsyncBody>
    </section>
  );
}

// The zero-result copy must follow the active filters, judged by the
// server-side total (not the current page length, so a sparse tail page never
// reads as "no data"). An exact Request ID miss gets its own explanation;
// other filter combinations get a generic one; an unfiltered empty scope keeps
// the shared default copy.
function RecordsTable({ report }: { report: any }) {
  const c = useConsole();
  const active = appliedFilters(c.filters);
  let empty: string | undefined;
  if (report.total === 0 && active.length > 0) {
    empty = active.length === 1 && active[0][0] === 'request_id'
      ? '未找到该 Request ID 对应的请求，请确认 ID 完整无误'
      : '当前筛选条件下无匹配请求，请调整或清空筛选后重试';
  }
  return (
    <DataTable
      empty={empty}
      columns={[
        col('时间', 'time'),
        col('Request ID', 'id'),
        col('公共模型', 'alias'),
        col('状态', 'state'),
        col('操作类型', 'operation_type'),
        col('Token总量', 'total_tokens', (value, row) => (row.usage_unit === 'characters' ? '不适用' : value ?? '未知')),
        { label: '已确认计费Token（输入 / 输出）', render: row => (row.usage_unit === 'characters' ? '不适用' : `${row.confirmed_input_tokens} / ${row.confirmed_output_tokens}`) },
        col('字符用量（已确认）', 'usage_characters', (value, row) => (row.usage_unit === 'characters' ? `${value ?? '未知'} / ${row.confirmed_characters ?? 0}` : '不适用')),
        col('音色', 'voice_id', (value, row) => (row.usage_unit === 'characters' ? value ?? '未知' : '不适用')),
        col('音频', 'audio_state', (value, row) => (row.usage_unit === 'characters' ? ({ ready: '可试听/下载', expired: '已过期', none: '无' } as Record<string, string>)[value] ?? value ?? '未知' : '不适用')),
        col('已确认租户费', 'fee_micro_usd', value => money(value)),
        col('已确认供应商成本', 'cost_micro_usd', value => money(value)),
        col('耗时ms', 'duration_ms'),
        col('待确认', 'pending'),
        {
          label: '操作',
          render: row => (
            <ActionButton label="详情 / 核对" onClick={() => requestDetail(c, row.id)} />
          ),
        },
      ]}
      values={report.items ?? report.data ?? []}
    />
  );
}
