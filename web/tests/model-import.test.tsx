import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ConsoleContext } from '../src/shared/context';
import { ModelsPage } from '../src/features/models';
import { ModelImportPanel } from '../src/features/model-import';

const baseModels = [
  { alias: 'alpha', kind: 'chat', enabled: true, revision: 1, candidates: [], summary: { sources: [] } },
  { alias: 'beta', kind: 'embeddings', enabled: true, revision: 1, candidates: [], summary: { sources: [] } },
  { alias: 'gamma', kind: 'video', enabled: true, revision: 1, candidates: [], summary: { sources: [] } },
];

function makeContext({
  models = baseModels,
  listing = ['alpha', 'beta'],
  importResponse,
}: {
  models?: any[];
  listing?: string[];
  importResponse?: any;
} = {}) {
  const calls: Array<{ path: string; method: string; body?: any }> = [];
  const reload = vi.fn(async () => true);
  const context = {
    user: { id: 'u-1', account: 'admin', platform: true },
    csrf: 'csrf',
    tenant: '',
    tenants: [],
    page: 'models',
    filters: {},
    pageNumber: 1,
    api: {
      request: async (path: string, method: string = 'GET', body?: any) => {
        calls.push({ path, method, body });
        if (path === 'upstreams/7/models') return { data: listing };
        if (path === 'upstreams/7/import-models') {
          return importResponse ?? {
            kind: 'embeddings',
            imported: 1,
            skipped: 1,
            failed: 0,
            results: [
              { remote_model: 'alpha', alias: 'alpha', kind: 'embeddings', status: 'imported', code: '' },
              { remote_model: 'beta', alias: 'beta', kind: 'embeddings', status: 'skipped', code: 'already_imported', existing_alias: 'beta' },
            ],
          };
        }
        return {};
      },
    },
    collection: async (path: string) => {
      // Model the service-discovery round trip. Resolving in the same tick as
      // the first render hid a race where a click landed on the still-disabled
      // read button; a short macrotask keeps the loading state exercised.
      if (path === 'upstreams') {
        await new Promise(resolve => setTimeout(resolve, 100));
        return [{ id: 7, name: 'Controlled source', enabled: true, execution_revision: 3 }];
      }
      if (path.includes('catalog')) return models;
      if (path === 'models') return models;
      if (path.includes('model-favorites')) return [];
      return [];
    },
    scoped: (path: string) => path,
    tenantPath: (resource: string) => resource,
    navigate: () => {},
    notice: vi.fn(),
    edit: () => {},
    detail: () => {},
    closeDetail: () => {},
    secret: () => {},
    role: () => 'owner',
    syncTenants: async () => {},
    reloadPage: () => {},
    reloadPageAndWait: reload,
    settlePage: () => {},
    readbackPending: false,
    setFilters: () => {},
    setPageNumber: () => {},
    logout: async () => {},
    openCallTest: async () => {},
    consumeHandoff: () => null,
    setPageAction: () => {},
    selectTenant: () => {},
    calls,
    reload,
  } as any;
  return context;
}

function renderPage(context: any) {
  return render(
    <ConsoleContext.Provider value={context}>
      <ModelsPage />
    </ConsoleContext.Provider>,
  );
}

function renderPanel(context: any, onImported = () => {}) {
  return render(
    <ConsoleContext.Provider value={context}>
      <ModelImportPanel onClose={() => {}} onImported={onImported} />
    </ConsoleContext.Provider>,
  );
}

// The read button stays disabled until the panel's asynchronous service list
// arrives. Clicking it earlier is a no-op (the handler needs the selected
// service), so wait for readiness instead of racing the load.
async function clickReadModels() {
  const button = await screen.findByRole('button', { name: '读取模型列表' });
  await waitFor(() => expect(button).toBeEnabled());
  fireEvent.click(button);
}

describe('model import panel', () => {
  it('reads the service listing, selects models and submits the chosen kind', async () => {
    const context = makeContext();
    const onImported = vi.fn();
    renderPanel(context, onImported);
    expect(await screen.findByRole('radio', { name: /对话（chat）/ })).toBeChecked();
    await clickReadModels();
    expect(await screen.findByLabelText('选择 alpha')).toBeInTheDocument();
    expect(screen.getByLabelText('别名 alpha')).toHaveValue('alpha');
    fireEvent.click(screen.getByLabelText('选择 alpha'));
    fireEvent.change(screen.getByLabelText('别名 alpha'), { target: { value: 'alpha-renamed' } });
    fireEvent.click(screen.getByRole('radio', { name: /文本向量（embeddings）/ }));
    fireEvent.click(screen.getByRole('button', { name: '导入所选模型' }));
    expect(await screen.findByText('导入结果 · 文本向量（embeddings）')).toBeInTheDocument();
    const submit = context.calls.find((call: any) => call.path === 'upstreams/7/import-models');
    expect(submit).toEqual({
      path: 'upstreams/7/import-models',
      method: 'POST',
      body: { kind: 'embeddings', items: [{ remote_model: 'alpha', alias: 'alpha-renamed' }] },
    });
    // Per-item results keep the selected capability and explain skips with the
    // existing alias instead of claiming the model was re-typed.
    expect(screen.getByText('已通过别名 beta 导入')).toBeInTheDocument();
    expect(screen.getAllByText('文本向量（embeddings）').length).toBeGreaterThanOrEqual(2);
    expect(onImported).toHaveBeenCalled();
  });

  it('keeps selection across search and reports selected count and paging', async () => {
    const listing = Array.from({ length: 30 }, (_, index) => `model-${String(index).padStart(2, '0')}`);
    const context = makeContext({ listing });
    renderPanel(context);
    await clickReadModels();
    await screen.findByLabelText('选择 model-00');
    expect(screen.getByText('第1组 · 共30项')).toBeInTheDocument();
    fireEvent.click(screen.getByLabelText('选择 model-00'));
    fireEvent.change(screen.getByLabelText('搜索可导入模型'), { target: { value: 'model-29' } });
    expect(await screen.findByLabelText('选择 model-29')).toBeInTheDocument();
    fireEvent.click(screen.getByLabelText('选择 model-29'));
    expect(screen.getByText('已选 2 项')).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText('搜索可导入模型'), { target: { value: '' } });
    expect(screen.getByText('第1组 · 共30项')).toBeInTheDocument();
    expect(screen.getByLabelText('选择 model-00')).toBeChecked();
    fireEvent.click(screen.getByRole('button', { name: '下一组' }));
    expect(screen.getByText('第2组 · 共30项')).toBeInTheDocument();
  });

  it('submits any listed alias and relays the server naming verdict in Chinese', async () => {
    const context = makeContext({
      listing: ['remote:bad', 'plain'],
      importResponse: {
        kind: 'chat',
        imported: 0,
        skipped: 0,
        failed: 1,
        results: [{ remote_model: 'remote:bad', alias: 'remote:bad', kind: 'chat', status: 'failed', code: 'invalid_model' }],
      },
    });
    renderPanel(context);
    await clickReadModels();
    const checkbox = await screen.findByLabelText('选择 remote:bad');
    // The relay API owns the naming rules. The panel must not restate them as
    // client-side predicates: it lets the operator select and submits as-is,
    // then shows the server's per-item rejection reason.
    expect(checkbox).toBeEnabled();
    fireEvent.click(checkbox);
    fireEvent.click(screen.getByRole('button', { name: '导入所选模型' }));
    expect(await screen.findByText(/公共模型别名不合法/)).toBeInTheDocument();
    const submit = context.calls.find((call: any) => call.path === 'upstreams/7/import-models');
    expect(submit.body).toEqual({ kind: 'chat', items: [{ remote_model: 'remote:bad', alias: 'remote:bad' }] });
  });

  it('disables the batch above the 100-item limit', async () => {
    const listing = Array.from({ length: 101 }, (_, index) => `bulk-${index}`);
    const context = makeContext({ listing });
    renderPanel(context);
    await clickReadModels();
    await screen.findByLabelText('选择 bulk-0');
    fireEvent.click(screen.getByRole('button', { name: '全选（当前筛选 101 项）' }));
    expect(screen.getByText(/单次最多导入 100 项/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '导入所选模型' })).toBeDisabled();
  });

  it('keeps the import results visible while the page readback is pending', async () => {
    const context = makeContext();
    const view = renderPage(context);
    fireEvent.click(await screen.findByRole('button', { name: '从服务导入' }));
    await clickReadModels();
    fireEvent.click(await screen.findByLabelText('选择 alpha'));
    // The post-write readback blanks the AsyncBody subtree. The panel and its
    // per-item results live outside that subtree and must survive.
    view.rerender(
      <ConsoleContext.Provider value={{ ...context, readbackPending: true }}>
        <ModelsPage />
      </ConsoleContext.Provider>,
    );
    expect(screen.getByText('正在读取当前范围…')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '导入所选模型' }));
    expect(await screen.findByText('导入结果 · 文本向量（embeddings）')).toBeInTheDocument();
    expect(screen.getByText('已导入')).toBeInTheDocument();
    expect(screen.getByText('正在读取当前范围…')).toBeInTheDocument();
  });

  it('renders the protocol column from the stored kind', async () => {
    renderPage(makeContext());
    expect(await screen.findByText('Chat Completions · 普通 / SSE（以服务核验和调用证据为准）')).toBeInTheDocument();
    expect(screen.getByText('Embeddings 文本向量（以服务核验和调用证据为准）')).toBeInTheDocument();
    expect(screen.getByText('视频生成（管理 API 提交，网关对话/向量端点拒绝）')).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText(/能力类型（/)).toBeNull());
  });
});
