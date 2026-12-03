import { useConsole } from '../shared/context';
import { enumLabel, money, sourceKind } from '../shared/format';
import { usePageAction } from '../shared/usePageAction';
import { usePageData } from '../shared/usePageData';
import { Actions, AsyncBody, col, DataTable, FactTree } from '../shared/ui';
import { editorAction, modelEditor, serviceEditor } from './editors';

export function ServicesPage() {
  const c = useConsole();
  usePageAction(c.user.platform ? '接入服务' : null, () => serviceEditor(c));
  const state = usePageData(async () => {
    // A non-platform member gets the boundary message only; the console must
    // not probe platform-only endpoints just to discard a 403.
    if (!c.user.platform) return { values: [], models: [] };
    const [values, models] = await Promise.all([c.collection('upstreams'), c.collection('models')]);
    return { values, models };
  });
  if (!c.user.platform) return <div className="empty">仅平台管理员可管理供应商端点。</div>;
  return (
    <AsyncBody state={state}>
      {({ values, models }) => (
        <section>
          <DataTable
            columns={[
              col('服务', 'name'),
              col('来源', 'source_kind', value => sourceKind(value)),
              col('视频协议', 'provider', value => (value === 'seedance' ? 'Seedance 2.0（方舟）' : 'MiniMax v2')),
              col('基础地址', 'url'),
              col('状态', 'enabled', value => (value ? '启用' : '停用')),
              {
                label: '关联模型',
                render: row => {
                  const related = models.filter((model: any) => model.candidates.some((candidate: any) => candidate.upstream_id === row.id));
                  return `${related.length} 个 · ${related.map((model: any) => `${model.alias}（候选优先级 ${model.candidates.find((candidate: any) => candidate.upstream_id === row.id).priority}）`).join('；')}`;
                },
              },
              {
                label: '核验事实',
                render: row => (row.check?.applicable ? enumLabel('state', row.check.state, row.check) : '未知 / 配置已变更'),
              },
              {
                label: '核验时间 / 配置版本',
                render: row => `${row.check?.finished_at ?? '未核验'} · 当前执行版本 ${row.execution_revision} · ${row.check ? `核验版本 ${row.check.execution_revision}${row.check.applicable ? '（适用）' : '（不适用）'}` : '无核验记录'}`,
              },
              {
                label: '操作',
                render: row => (
                  <Actions
                    handlers={[
                      ['编辑', () => serviceEditor(c, row)],
                      ['核验', async () => {
                        try {
                          const value = await c.api.request(`upstreams/${row.id}/check`, 'POST', { expected_execution_revision: row.execution_revision });
                          c.detail('当前配置核验', <FactTree value={value} />);
                        } catch (error) {
                          c.notice(error instanceof Error ? error.message : String(error));
                        }
                      }],
                      ['详情', () => c.detail('服务详情', <FactTree value={row} />)],
                      ['关联模型', () => {
                        const related = models.filter((model: any) => model.candidates.some((candidate: any) => candidate.upstream_id === row.id));
                        c.detail(
                          '服务关联模型（优先级属于各模型候选）',
                          <FactTree value={related} />,
                          related.map((model: any) => ({
                            label: `编辑 · ${model.alias}`,
                            onClick: async () => { c.closeDetail(); await editorAction(c, () => modelEditor(c, model)); },
                          })),
                        );
                      }],
                    ]}
                  />
                ),
              },
            ]}
            values={values}
          />
        </section>
      )}
    </AsyncBody>
  );
}

export { money };
