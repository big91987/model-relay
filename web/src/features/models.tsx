import { useState } from 'react';
import { useConsole } from '../shared/context';
import { enumLabel, money, sourceKind } from '../shared/format';
import { usePageAction } from '../shared/usePageAction';
import { usePageData } from '../shared/usePageData';
import { Actions, AsyncBody, col, DataTable, FactTree } from '../shared/ui';
import { boundEditor, editorAction, grantEditor, modelEditor, priceEditor, speechAsyncEditor, speechCloneEditor, speechDesignEditor } from './editors';
import { ModelImportPanel } from './model-import';

// protocol names the capability a model actually speaks. It follows the stored
// kind so an imported embeddings/video model is never shown as Chat
// Completions; unknown values stay diagnosable instead of being mapped to chat.
export function protocol(value: any): string {
  const kind = value?.kind ?? 'chat';
  if (kind === 'chat') return 'Chat Completions · 普通 / SSE（以服务核验和调用证据为准）';
  if (kind === 'embeddings') return 'Embeddings 文本向量（以服务核验和调用证据为准）';
  if (kind === 'video') return '视频生成（管理 API 提交，网关对话/向量端点拒绝）';
  if (kind === 'speech') return '语音合成（管理 API 提交，字符计量；网关对话/向量端点拒绝）';
  return `能力类型（${String(kind)}）（以服务核验和调用证据为准）`;
}

function sources(model: any): string {
  const items = model.summary?.sources ?? [];
  return items.map((source: any) => `${source.name} · ${sourceKind(source.source_kind)}`).join('；') || '无候选服务';
}

function prices(model: any): string {
  const items = model.summary?.sources ?? [];
  if (model.kind === 'speech') {
    return items.map((source: any) => `${source.name}：${money(source.tenant_character_rate)} / 百万字符`).join('；') || '未定价';
  }
  return items.map((source: any) => `${source.name}：输入 ${money(source.tenant_input_rate)} / 输出 ${money(source.tenant_output_rate)} / 百万Token`).join('；') || '未定价';
}

function latency(model: any): string {
  const value = model.summary?.average_duration_ms;
  return value === null || value === undefined ? '未测（当前范围无已结束调用）' : `${value.toFixed(0)} ms（当前范围已结束调用均值）`;
}

export function ModelsPage() {
  const c = useConsole();
  const [importing, setImporting] = useState(false);
  usePageAction(c.user.platform ? '接入模型' : null, () => editorAction(c, () => modelEditor(c)));
  const state = usePageData(async () => {
    const catalog = await c.collection(c.scoped(c.user.platform ? 'catalog?include_ungranted=true' : 'catalog'));
    const values = c.user.platform ? await c.collection('models') : catalog;
    const summarized = values.map((model: any) => ({ ...model, summary: catalog.find((value: any) => value.alias === model.alias)?.summary }));
    // 收藏按用户维度读取并按可见目录过滤。读取失败（例如 schema 3 兼容安装
    // 没有收藏表）只降级收藏功能，绝不阻塞模型列表主体。
    let favorites: string[] = [];
    let favoritesFailed = false;
    try {
      favorites = await c.collection(c.scoped(c.user.platform ? 'model-favorites?include_ungranted=true' : 'model-favorites'));
    } catch {
      favoritesFailed = true;
    }
    return { values: summarized, favorites, favoritesFailed };
  });
  return (
    <>
      <AsyncBody state={state}>
        {({ values, favorites, favoritesFailed }) => (
          <ModelsTable
            values={values}
            favorites={favorites}
            favoritesFailed={favoritesFailed}
            onImport={c.user.platform ? () => setImporting(true) : undefined}
          />
        )}
      </AsyncBody>
      {importing ? <ModelImportPanel onClose={() => setImporting(false)} onImported={() => state.retry()} /> : null}
    </>
  );
}

function ModelsTable({ values, favorites, favoritesFailed, onImport }: { values: any[]; favorites: string[]; favoritesFailed: boolean; onImport?: () => void }) {
  const c = useConsole();
  const [favorited, setFavorited] = useState<Set<string>>(new Set(favorites));
  const [favoritesOnly, setFavoritesOnly] = useState(false);
  const [inflight, setInflight] = useState<string | null>(null);

  const toggleFavorite = async (alias: string) => {
    if (inflight === alias) return;
    const active = favorited.has(alias);
    setInflight(alias);
    try {
      await c.api.request(c.scoped(`model-favorites/${encodeURIComponent(alias)}`), active ? 'DELETE' : 'PUT');
      setFavorited(previous => {
        const next = new Set(previous);
        if (active) next.delete(alias);
        else next.add(alias);
        return next;
      });
    } catch (error) {
      c.notice(`收藏保存失败：${error instanceof Error ? error.message : String(error)}；显示状态未变，请重试。`);
    } finally {
      setInflight(null);
    }
  };

  const favoriteButton = (row: any) => {
    const active = favorited.has(row.alias);
    return (
      <button
        type="button"
        className="favorite-toggle"
        aria-pressed={active}
        disabled={inflight === row.alias}
        onClick={() => {
          void toggleFavorite(row.alias);
        }}
      >
        {active ? '已收藏' : '收藏'}
      </button>
    );
  };

  const visible = favoritesOnly ? values.filter((row: any) => favorited.has(row.alias)) : values;
  return (
    <section>
      <div className="toolbar">
        <button type="button" aria-pressed={favoritesOnly} onClick={() => setFavoritesOnly(value => !value)}>
          {favoritesOnly ? '仅看收藏：开' : '仅看收藏'}
        </button>
        {onImport ? (
          <button type="button" onClick={onImport}>
            从服务导入
          </button>
        ) : null}
      </div>
      {favoritesFailed ? <p className="favorites-unavailable">收藏读取失败，收藏功能暂不可用；模型列表不受影响。</p> : null}
      {favoritesOnly && visible.length === 0 ? (
        <div>
          <div className="empty">暂无收藏模型；在模型行点「收藏」后会出现在这里。</div>
          <div className="toolbar">
            <button type="button" onClick={() => setFavoritesOnly(false)}>
              查看全部模型
            </button>
          </div>
        </div>
      ) : (
        <DataTable
          columns={[
            ...(favoritesFailed ? [] : [{ label: '收藏', render: (row: any) => favoriteButton(row) }]),
            col('公共模型', 'alias'),
            { label: '来源 / 类型', render: row => sources(row) },
            { label: '路由策略', render: row => enumLabel('routing_strategy', row.routing_strategy ?? 'weighted') },
            { label: '协议能力', render: row => protocol(row) },
            col('状态', 'enabled', value => (value ? '启用' : '停用')),
            { label: '当前租户价格（USD）', render: row => prices(row) },
            { label: '调用延迟', render: row => latency(row) },
            col('版本', 'revision'),
            {
              label: '操作',
              render: row => {
                const handlers: Array<[string, () => void | Promise<void>]> = [];
                if (c.user.platform) {
                  handlers.push(
                    ['编辑', () => editorAction(c, () => modelEditor(c, row))],
                    ['启停', () => {
                      c.edit({
                        title: `确认模型启停 · ${row.alias}`,
                        fields: [{ name: 'enabled', label: '启用', type: 'checkbox', value: !row.enabled }],
                        submit: values =>
                          c.api.request(`models/${encodeURIComponent(row.alias)}`, 'PATCH', {
                            expected_revision: row.revision,
                            enabled: values.enabled,
                            candidates: row.candidates.map(({ upstream_id, remote_model, enabled, priority, weight }: any) => ({ upstream_id, remote_model, enabled, priority, weight })),
                          }),
                      });
                    }],
                    ['租户授权', () => editorAction(c, () => grantEditor(c, row.alias))],
                    ...(row.kind === 'speech' ? [['长文本配置', () => editorAction(c, () => speechAsyncEditor(c, row.alias))] as [string, () => void], ['音色复刻配置', () => editorAction(c, () => speechCloneEditor(c, row.alias))] as [string, () => void], ['文字设计配置', () => editorAction(c, () => speechDesignEditor(c, row.alias))] as [string, () => void]] : []),
                    ['上界', () => boundEditor(c, row.alias)],
                    ['详情', async () => {
                      const [versions, bounds] = await Promise.all([
                        c.collection(`models/${encodeURIComponent(row.alias)}/prices`),
                        c.collection(`models/${encodeURIComponent(row.alias)}/bounds`),
                      ]);
                      c.detail('模型与候选、价格及上界依据', <FactTree value={{ model: row, prices: versions, bounds }} />, [
                        { label: '发布新价', onClick: async () => { c.closeDetail(); await editorAction(c, () => priceEditor(c, row.alias)); } },
                      ]);
                    }],
                  );
                }
                handlers.push(['调用测试', () => c.openCallTest(row.alias)]);
                return <Actions handlers={handlers} />;
              },
            },
          ]}
          values={visible}
        />
      )}
    </section>
  );
}
