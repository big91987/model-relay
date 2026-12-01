import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ConsoleContext } from '../src/shared/context';
import { ModelsPage } from '../src/features/models';

const models = [
  { alias: 'alpha', enabled: true, revision: 1, candidates: [], summary: { sources: [] } },
  { alias: 'beta', enabled: true, revision: 1, candidates: [], summary: { sources: [] } },
];

function makeContext({ favorites = [], favoritesFail = false }: { favorites?: string[]; favoritesFail?: boolean } = {}) {
  const calls: Array<{ path: string; method: string }> = [];
  const context = {
    user: { id: 'u-1', account: 'admin', platform: true },
    csrf: 'csrf',
    tenant: '',
    tenants: [],
    page: 'models',
    filters: {},
    pageNumber: 1,
    api: {
      request: async (path: string, method: string = 'GET') => {
        calls.push({ path, method });
        return {};
      },
    },
    collection: async (path: string) => {
      if (path.includes('catalog')) return models;
      if (path === 'models') return models;
      if (path.includes('model-favorites')) {
        if (favoritesFail) throw new Error('storage_unavailable');
        return favorites;
      }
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
    reloadPageAndWait: async () => true,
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
  } as any;
  return context;
}

function renderModels(context: any) {
  return render(
    <ConsoleContext.Provider value={context}>
      <ModelsPage />
    </ConsoleContext.Provider>,
  );
}

describe('models favorites', () => {
  it('degrades when the favorites read fails without taking the list down', async () => {
    const context = makeContext({ favoritesFail: true });
    renderModels(context);
    expect(await screen.findByText('alpha')).toBeInTheDocument();
    expect(screen.getByText(/收藏读取失败，收藏功能暂不可用/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '收藏' })).toBeNull();
  });

  it('writes a favorite and reflects aria-pressed after the write succeeds', async () => {
    const context = makeContext();
    renderModels(context);
    const [favorite] = await screen.findAllByRole('button', { name: '收藏' });
    expect(favorite).toHaveAttribute('aria-pressed', 'false');
    fireEvent.click(favorite);
    await waitFor(() => expect(screen.getAllByRole('button', { name: '已收藏' })[0]).toHaveAttribute('aria-pressed', 'true'));
    expect(context.calls).toContainEqual({ path: 'model-favorites/alpha', method: 'PUT' });
    fireEvent.click(screen.getAllByRole('button', { name: '已收藏' })[0]);
    await waitFor(() => expect(screen.getAllByRole('button', { name: '收藏' }).length).toBeGreaterThan(0));
    expect(context.calls).toContainEqual({ path: 'model-favorites/alpha', method: 'DELETE' });
  });

  it('shows the empty favorites state and restores the full list', async () => {
    renderModels(makeContext());
    expect(await screen.findByText('alpha')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '仅看收藏' }));
    expect(await screen.findByText(/暂无收藏模型/)).toBeInTheDocument();
    expect(screen.queryByText('alpha')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '查看全部模型' }));
    expect(await screen.findByText('alpha')).toBeInTheDocument();
  });

  it('favorites-only filter keeps favorited rows and hides the rest', async () => {
    renderModels(makeContext({ favorites: ['beta'] }));
    expect(await screen.findByText('alpha')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '仅看收藏' }));
    expect(screen.getByRole('button', { name: '仅看收藏：开' })).toBeInTheDocument();
    expect(screen.getByText('beta')).toBeInTheDocument();
    expect(screen.queryByText('alpha')).toBeNull();
  });
});
