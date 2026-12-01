import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { EditorDialog } from '../src/app/dialogs';

function baseProps(overrides: Record<string, any> = {}) {
  return {
    state: {
      config: {
        title: '创建Key',
        fields: [
          { name: 'name', label: '名称', required: true },
          { name: 'token', label: '凭据', type: 'password', sensitive: true },
        ],
        submit: vi.fn().mockResolvedValue({}),
      },
    },
    forbiddenNonce: 0,
    onClose: vi.fn(),
    onSecret: vi.fn(),
    onDetail: vi.fn(),
    onNotice: vi.fn(),
    reloadAfterWrite: vi.fn().mockResolvedValue(undefined),
    onUseInCallTest: vi.fn().mockResolvedValue(undefined),
    readOperation: vi.fn().mockResolvedValue({ action: 'key.create' }),
    ...overrides,
  } as any;
}

describe('EditorDialog', () => {
  it('prevents a duplicate submit while the first write is in flight', async () => {
    let release: (value: unknown) => void = () => {};
    const submit = vi.fn().mockImplementation(() => new Promise(resolve => { release = resolve; }));
    const props = baseProps();
    props.state.config.submit = submit;
    render(<EditorDialog {...props} />);
    const save = screen.getByRole('button', { name: '保存' });
    fireEvent.submit(document.getElementById('editor-form')!);
    fireEvent.submit(document.getElementById('editor-form')!);
    expect(submit).toHaveBeenCalledTimes(1);
    release({});
    await waitFor(() => expect(props.reloadAfterWrite).toHaveBeenCalled());
  });

  it('enters an unknown-result state without offering save and supports safe readback', async () => {
    const props = baseProps();
    props.state.config.submit = vi.fn().mockRejectedValue(new TypeError('network down'));
    render(<EditorDialog {...props} />);
    fireEvent.submit(document.getElementById('editor-form')!);
    await waitFor(() => expect(document.getElementById('editor-error')?.textContent).toContain('写入结果未知'));
    const save = document.getElementById('editor-save') as HTMLButtonElement;
    expect(save.hidden).toBe(true);
    fireEvent.click(screen.getByRole('button', { name: '安全读回' }));
    await waitFor(() => expect(props.readOperation).toHaveBeenCalled());
    expect(props.onDetail).toHaveBeenCalledWith(expect.objectContaining({ title: '操作已提交，秘密不可恢复' }));
  });

  it('shows server rejections in Chinese and keeps the draft', async () => {
    const { ConsoleError } = await import('../src/shared/errors');
    const props = baseProps();
    props.state.config.submit = vi.fn().mockRejectedValue(new ConsoleError('revision_conflict', 409));
    render(<EditorDialog {...props} />);
    fireEvent.submit(document.getElementById('editor-form')!);
    await waitFor(() => expect(document.getElementById('editor-error')?.textContent).toContain('操作失败：数据已被更新，请重新读取后再试'));
    expect((document.getElementById('field-name') as HTMLInputElement).value).toBe('');
  });

  it('clears sensitive fields when the scope is forbidden', async () => {
    const props = baseProps();
    const { rerender } = render(<EditorDialog {...props} />);
    const secret = document.getElementById('field-token') as HTMLInputElement;
    secret.value = 'secret-draft';
    rerender(<EditorDialog {...props} forbiddenNonce={1} />);
    expect(secret.value).toBe('');
  });

  it('discloses an acknowledged write whose post-write readback failed', async () => {
    const props = baseProps();
    props.state.config.submit = vi.fn().mockResolvedValue({});
    props.reloadAfterWrite = vi.fn().mockRejectedValue(new Error('readback failed'));
    render(<EditorDialog {...props} />);
    fireEvent.submit(document.getElementById('editor-form')!);
    await waitFor(() => expect(props.onNotice).toHaveBeenCalledWith('写入已确认，但读取失败；请重试读取，不要重复写入。'));
    expect(document.getElementById('editor-form')!.dataset.readback).toBe('failed');
    expect(props.onNotice).not.toHaveBeenCalledWith('写入已确认；当前范围已更新。');
  });

  it('shows a one-time secret as a password without a save action', () => {
    const props = baseProps({ state: { secret: { key: 'sk-once' } } });
    render(<EditorDialog {...props} />);
    const input = screen.getByLabelText('一次性API Key') as HTMLInputElement;
    expect(input.value).toBe('sk-once');
    expect(input.type).toBe('password');
    expect((document.getElementById('editor-save') as HTMLButtonElement).hidden).toBe(true);
    expect(screen.queryByRole('button', { name: '显式用于调用测试' })).not.toBeNull();
  });
});
