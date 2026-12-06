import { render } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ConsoleContext, type ConsoleContextValue } from '../src/shared/context';
import { usePageReadback } from '../src/shared/pageReadback';

function Probe({ loading, error }: { loading: boolean; error?: Error | null }) {
  usePageReadback(loading, error);
  return null;
}

function harness(settlePage: (success: boolean) => void) {
  const value = { settlePage } as unknown as ConsoleContextValue;
  return ({ loading, error }: { loading: boolean; error?: Error | null }) => (
    <ConsoleContext.Provider value={value}>
      <Probe loading={loading} error={error} />
    </ConsoleContext.Provider>
  );
}

describe('usePageReadback', () => {
  it('settles once after the primary reads finish successfully', () => {
    const settlePage = vi.fn();
    const View = harness(settlePage);
    const { rerender } = render(<View loading />);
    expect(settlePage).not.toHaveBeenCalled();
    rerender(<View loading={false} />);
    expect(settlePage).toHaveBeenCalledTimes(1);
    expect(settlePage).toHaveBeenCalledWith(true);
    rerender(<View loading={false} />);
    expect(settlePage).toHaveBeenCalledTimes(1);
  });

  it('reports a failed read only after loading ends', () => {
    const settlePage = vi.fn();
    const View = harness(settlePage);
    render(<View loading={false} error={new Error('read failed')} />);
    expect(settlePage).toHaveBeenCalledWith(false);
  });

  it('tolerates a context without a settle hook (isolated component tests)', () => {
    const value = {} as ConsoleContextValue;
    expect(() => render(<ConsoleContext.Provider value={value}><Probe loading={false} /></ConsoleContext.Provider>)).not.toThrow();
  });
});
