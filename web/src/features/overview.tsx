import { useConsole } from '../shared/context';
import { money } from '../shared/format';
import { usePageAction } from '../shared/usePageAction';
import { usePageData } from '../shared/usePageData';
import { AsyncBody, col, DataTable, TechnicalValue } from '../shared/ui';

function sources(model: any): string {
  const items = model.summary?.sources ?? [];
  return items.map((source: any) => `${source.name} · ${source.source_kind === 'provider' ? '供应商API' : source.source_kind === 'self_hosted' ? '已有自托管' : '待确认'}`).join('；') || '无候选服务';
}

function latency(model: any): string {
  const value = model.summary?.average_duration_ms;
  return value === null || value === undefined ? '未测（当前范围无已结束调用）' : `${value.toFixed(0)} ms（当前范围已结束调用均值）`;
}

export function OverviewPage() {
  const c = useConsole();
  usePageAction('发起调用', () => c.navigate('playground'));
  const state = usePageData(async () => {
    const report = await c.api.request(c.scoped('workspace/overview'));
    const models = await c.collection(c.scoped('catalog'));
    return { report, models };
  });
  return (
    <AsyncBody state={state}>
      {({ report, models }) => {
        const points = report.trend ?? [];
        const maximum = Math.max(1, ...points.map((point: any) => Number(point.requests)));
        return (
          <section>
            <div className="cards">
              {[
                ['今日调用', report.requests_today],
                ['今日成功率', report.success_rate_percent === null || report.success_rate_percent === undefined ? '暂无样本' : `${report.success_rate_percent.toFixed(2)}%`],
                ['本月已确认费用', money(report.confirmed_fee_micro_usd)],
                ['已结束调用平均延迟', report.average_duration_ms === null || report.average_duration_ms === undefined ? '暂无样本' : `${report.average_duration_ms.toFixed(0)} ms`],
              ].map(([label, value]) => (
                <div className="card" key={String(label)}>
                  <p>{label}</p>
                  <div className="metric">{String(value)}</div>
                </div>
              ))}
            </div>
            <div className="overview-charts">
              <div className="card">
                <h2>近7日调用趋势</h2>
                <p>当前人员与租户范围 · UTC日期 · 缺少最终用量不视为零费用</p>
                {points.length ? (
                  <div className="chart-bars">
                    {points.map((point: any) => (
                      <div className="bar" key={point.day}>
                        <span>{point.day}</span>
                        <progress max={maximum} value={Number(point.requests)} aria-label={`${point.day}请求 ${point.requests}，成功 ${point.successes}`} />
                        <span>{point.requests} 次</span>
                      </div>
                    ))}
                  </div>
                ) : (
                  <div className="empty">当前范围近7日暂无调用</div>
                )}
              </div>
              <div className="card">
                <h2>租户费用分布</h2>
                <p>{report.period} · 已确认租户费，不包含未知费用</p>
                <DataTable
                  columns={[col('租户', 'name'), col('已确认', 'fee_micro_usd', value => money(value)), col('待确认尝试', 'pending')]}
                  values={report.tenant_distribution ?? []}
                />
              </div>
            </div>
            <div className="card">
              <h2>待确认与保守预留</h2>
              <p>{`${report.pending_attempts} 个待确认尝试 · ${report.legacy_pending_requests} 个历史未定价请求 · 费用预留 ${money(report.reserved_micro_usd)}（不代表历史未知费用为零）`}</p>
              <button type="button" onClick={() => c.navigate('records')}>查看请求与核对</button>
              <button type="button" onClick={() => c.navigate('usage')}>查看用量分析</button>
            </div>
            <div className="card">
              <h2>当前范围模型状态</h2>
              <DataTable
                columns={[
                  col('公共模型', 'alias'),
                  col('状态', 'enabled', value => (value ? '启用' : '停用')),
                  { label: '来源 / 类型', render: row => sources(row) },
                  { label: '调用延迟', render: row => latency(row) },
                  {
                    label: '操作',
                    render: row => (
                      <button type="button" onClick={() => { void c.openCallTest(row.alias); }}>调用测试</button>
                    ),
                  },
                ]}
                values={models}
              />
              <button type="button" onClick={() => c.navigate('models')}>管理模型</button>
              <button type="button" onClick={() => c.navigate('limits')}>查看预算</button>
            </div>
          </section>
        );
      }}
    </AsyncBody>
  );
}

export function DetailValue({ value }: { value: any }) {
  return <TechnicalValue value={value} />;
}
