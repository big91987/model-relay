import { useConsole } from '../shared/context';
import { money } from '../shared/format';
import { usePageAction } from '../shared/usePageAction';
import { usePageData } from '../shared/usePageData';
import { ActionButton, AsyncBody, col, DataTable, FactTree, FilterForm } from '../shared/ui';
import { exportData, requestDetail } from './editors';

export function RecordsPage() {
  const c = useConsole();
  usePageAction('导出筛选', () => exportData(c, `workspace/requests/export?${new URLSearchParams(c.filters)}`));
  const state = usePageData(async () => {
    const query = new URLSearchParams({ ...c.filters, page: String(c.pageNumber) }).toString();
    const report = await c.api.request(c.scoped(`workspace/requests?${query}`));
    return { report };
  });
  const canAudit = c.user.platform || c.role() === 'administrator';
  return (
    <AsyncBody state={state}>
      {({ report }) => (
        <section>
          <FilterForm />
          <p>Token总量为原始上游响应，未知保持未知；已确认计费Token累计全部尝试及核对差额，待确认不视为零用量。</p>
          {canAudit ? (
            <ActionButton label="管理审计" onClick={async () => {
              const audit = await c.api.request(c.scoped('audit'));
              c.detail('人员与配置审计（最近100条）', <FactTree value={audit} />);
            }} />
          ) : null}
          <DataTable
            columns={[
              col('时间', 'time'),
              col('Request ID', 'id'),
              col('公共模型', 'alias'),
              col('状态', 'state'),
              col('Token总量', 'total_tokens'),
              { label: '已确认计费Token（输入 / 输出）', render: row => `${row.confirmed_input_tokens} / ${row.confirmed_output_tokens}` },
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
          <div className="toolbar">
            <button type="button" disabled={c.pageNumber <= 1} onClick={() => c.setPageNumber(c.pageNumber - 1)}>上一页</button>
            <span>{`第${c.pageNumber}页 · ${report.total}条`}</span>
            <button type="button" disabled={c.pageNumber * report.page_size >= report.total} onClick={() => c.setPageNumber(c.pageNumber + 1)}>下一页</button>
          </div>
        </section>
      )}
    </AsyncBody>
  );
}
