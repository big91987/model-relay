import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ConsoleContext } from '../src/shared/context';
import { DataTable, col } from '../src/shared/ui';

const context = {
  notice: () => {},
} as any;

function renderTable(values: any[]) {
  return render(
    <ConsoleContext.Provider value={context}>
      <DataTable columns={[col('名称', 'name'), col('标识', 'id')]} values={values} />
    </ConsoleContext.Provider>,
  );
}

describe('DataTable', () => {
  it('shows an explicit empty state', () => {
    renderTable([]);
    expect(screen.getByText('当前范围暂无数据')).toBeInTheDocument();
  });

  it('searches only the current list', () => {
    renderTable([{ name: 'alpha', id: 'a-1' }, { name: 'beta', id: 'b-1' }]);
    fireEvent.change(screen.getByLabelText('搜索当前列表'), { target: { value: 'beta' } });
    expect(screen.getByText('beta')).toBeInTheDocument();
    expect(screen.queryByText('alpha')).toBeNull();
  });

  it('groups long lists and keeps every row reachable', () => {
    const values = Array.from({ length: 30 }, (_, index) => ({ name: `row-${index}`, id: `id-${index}` }));
    renderTable(values);
    expect(screen.getByText('第1组 · 共30项')).toBeInTheDocument();
    expect(screen.queryByText('row-29')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '下一组' }));
    expect(screen.getByText('row-29')).toBeInTheDocument();
  });
});
