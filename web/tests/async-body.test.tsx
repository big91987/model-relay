import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ConsoleContext } from '../src/shared/context';
import { AsyncBody } from '../src/shared/ui';

interface RowState {
  data?: { value: string };
  loading: boolean;
  error?: Error;
  retry: () => void;
}

function body(readbackPending: boolean, state: RowState) {
  return (
    <ConsoleContext.Provider value={{ readbackPending } as any}>
      <AsyncBody state={state}>{data => <p>{data.value}</p>}</AsyncBody>
    </ConsoleContext.Provider>
  );
}

describe('AsyncBody readback lifecycle', () => {
  const settled: RowState = { data: { value: 'settled-row' }, loading: false, error: undefined, retry: () => {} };

  it('shows settled rows once the scope has been read', () => {
    render(body(false, settled));
    expect(screen.getByText('settled-row')).toBeTruthy();
  });

  it('withholds old rows while an acknowledged write re-reads the scope', () => {
    const { rerender } = render(body(false, settled));
    expect(screen.getByText('settled-row')).toBeTruthy();
    rerender(body(true, settled));
    expect(screen.queryByText('settled-row')).toBeNull();
    expect(screen.getByText('正在读取当前范围…')).toBeTruthy();
    rerender(body(false, settled));
    expect(screen.getByText('settled-row')).toBeTruthy();
  });

  it('keeps a failed read explicit with the retry action instead of stale rows', () => {
    render(body(false, { ...settled, data: undefined, error: new Error('boom') }));
    expect(screen.getByText('读取失败：boom。旧数据未作为当前事实展示。')).toBeTruthy();
    expect(screen.getByRole('button', { name: '重试读取' })).toBeTruthy();
    expect(screen.queryByText('settled-row')).toBeNull();
  });
});
