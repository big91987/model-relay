import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SpeechPage } from '../src/features/speech';
import { SpeechAsyncDetail, SpeechAsyncTaskList } from '../src/features/speech-async';
import { ConsoleContext, type ConsoleContextValue } from '../src/shared/context';

// 后台长文本配音页面：显式模式切换（不自动提交）、计数字符口径、超限本地
// 拒绝且保留输入、异步提交体、未知提交文案、任务列表与详情/下载。全部 HTTP
// 走 ApiClient 桩，不注入演示任务或假音频。

const asyncModel = { alias: 'voice-a', enabled: true, kind: 'speech', tenant_character_rate: 1000000, async_speech_enabled: true, async_speech_character_limit: 1000 };
const instantOnly = { alias: 'voice-b', enabled: true, kind: 'speech', tenant_character_rate: 1000000, async_speech_enabled: false, async_speech_character_limit: null };
const catalog = [asyncModel, instantOnly];
const keys = [{ id: 'key-1', name: '语音 Key', hint: 'mr_controlled', usable: true, speech_models: ['voice-a', 'voice-b'] }];
const voiceListing = { alias: 'voice-a', voices: [{ voice_id: 'male-qn-qingse', voice_name: '青涩青年音色' }], fetched_at: '2026-12-03T12:00:00Z', cached: false };

function task(overrides: Record<string, any> = {}) {
  return {
    request_id: 'req-async-1',
    state: 'queued',
    error_code: '',
    alias: 'voice-a',
    voice_id: 'male-qn-qingse',
    voice_name: '青涩青年音色',
    input_mode: 'text',
    text_characters: 4,
    character_limit: 1000,
    params: '{"pitch":0,"speed":1,"vol":1}',
    usage_characters: null,
    confirmed_characters: 0,
    fee_status: 'pending',
    fee_source: 'unknown',
    cost_micro_usd: null,
    fee_micro_usd: null,
    audio_state: 'none',
    audio_format: 'mp3',
    audio_bytes: 0,
    retained_until: null,
    created_at: '2026-12-03T12:00:00Z',
    submitted_at: '2026-12-03T12:00:00Z',
    provider_started_at: null,
    provider_completed_at: null,
    results_fetched_at: null,
    state_changed_at: '2026-12-03T12:00:00Z',
    provider_task_id: 'remote-1',
    provider_state: '',
    provider_message: '',
    last_poll_error: '',
    operation: 'op-1',
    fetch_deadline: null,
    ...overrides,
  };
}

function stub(requestImpl?: (path: string, method?: string, body?: any) => any) {
  const value: any = {
    collection: vi.fn(async (path: string) => (path.includes('keys') ? keys : catalog)),
    scoped: vi.fn((path: string) => `${path}${path.includes('?') ? '&' : '?'}tenant=t1`),
    tenantPath: vi.fn((path: string) => `tenants/t1/${path}`),
    api: { request: vi.fn(), download: vi.fn(), url: vi.fn((path: string) => '/admin/api/' + path) },
    notice: vi.fn(),
    navigate: vi.fn(),
    detail: vi.fn(),
    closeDetail: vi.fn(),
    setFilters: vi.fn(),
    user: { id: 'user-1', account: 'admin', platform: true },
    tenant: 't1',
    filters: {},
    role: () => 'administrator',
  } as unknown as ConsoleContextValue & any;
  value.api.request = vi.fn(async (path: string, method?: string, body?: any) => {
    if (requestImpl) {
      const custom = await requestImpl(path, method, body);
      if (custom !== undefined) return custom;
    }
    if (path.startsWith('speech/voices')) return voiceListing;
    if (path.startsWith('speech/async-syntheses') && method === 'POST') return task();
    if (path.startsWith('speech/async-syntheses')) return { data: [task()], next_cursor: null };
    return {};
  });
  return value;
}

async function renderAsyncPage(requestImpl?: (path: string, method?: string, body?: any) => any) {
  const value = stub(requestImpl);
  render(
    <ConsoleContext.Provider value={value}>
      <SpeechPage />
    </ConsoleContext.Provider>,
  );
  await waitFor(() => expect((screen.getByLabelText('系统音色') as HTMLSelectElement).value).toBe('male-qn-qingse'));
  fireEvent.click(screen.getByLabelText('后台长文本配音'));
  await screen.findByRole('button', { name: '提交后台长文本配音' });
  return value;
}

function asyncPosts(value: any): any[] {
  return value.api.request.mock.calls.filter((call: any[]) => String(call[0]).startsWith('speech/async-syntheses?') && call[1] === 'POST');
}

let createObjectURL: any;
let revokeObjectURL: any;

beforeEach(() => {
  createObjectURL = vi.fn(() => 'blob:controlled');
  revokeObjectURL = vi.fn();
  (URL as any).createObjectURL = createObjectURL;
  (URL as any).revokeObjectURL = revokeObjectURL;
  vi.spyOn(HTMLMediaElement.prototype, 'play').mockImplementation(() => Promise.resolve());
  vi.spyOn(HTMLMediaElement.prototype, 'pause').mockImplementation(() => undefined);
  vi.spyOn(HTMLMediaElement.prototype, 'load').mockImplementation(() => undefined);
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe('background speech mode', () => {
  it('switches explicitly without submitting and filters to async-enabled models', async () => {
    const value = await renderAsyncPage();
    expect(asyncPosts(value)).toHaveLength(0);
    expect(document.querySelector('[data-speech-mode]')?.getAttribute('data-speech-mode')).toBe('async');
    const modelSelect = screen.getByLabelText('语音模型') as HTMLSelectElement;
    expect([...modelSelect.options].map(option => option.value)).toEqual(['voice-a']);
    // The counted rule mirrors the server: 你好 is four counted characters.
    fireEvent.change(screen.getByLabelText('文本'), { target: { value: '你好' } });
    expect(document.querySelector('[data-speech-async-char-count]')?.textContent).toBe('4');
    expect(document.querySelector('[data-speech-async-limit]')?.textContent).toBe('1000');
    expect(asyncPosts(value)).toHaveLength(0);
  });

  it('rejects an over-limit text locally, keeps the input and never truncates', async () => {
    const value = await renderAsyncPage();
    const over = '汉'.repeat(501);
    fireEvent.change(screen.getByLabelText('文本'), { target: { value: over } });
    expect(document.querySelector('[data-speech-async-char-count]')?.textContent).toBe('1002');
    await screen.findByText(/当前 1002 \/ 上限 1000 计数字符/);
    fireEvent.click(screen.getByRole('button', { name: '提交后台长文本配音' }));
    expect(asyncPosts(value)).toHaveLength(0);
    expect((screen.getByLabelText('文本') as HTMLTextAreaElement).value).toBe(over);
    expect((screen.getByRole('button', { name: '提交后台长文本配音' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('submits the boundary once with the direct-text contract and shows the durable state', async () => {
    const value = await renderAsyncPage();
    fireEvent.change(screen.getByLabelText('文本'), { target: { value: '汉'.repeat(500) } });
    const button = screen.getByRole('button', { name: '提交后台长文本配音' });
    fireEvent.click(button);
    fireEvent.click(button);
    await screen.findByText('已受理/排队中');
    const posts = asyncPosts(value);
    expect(posts).toHaveLength(1);
    expect(posts[0][0]).toBe('speech/async-syntheses?tenant=t1');
    expect(posts[0][2]).toMatchObject({ alias: 'voice-a', voice_id: 'male-qn-qingse', input_mode: 'text' });
    expect(posts[0][2].stream).toBeUndefined();
    expect(posts[0][4]).toEqual({ keyID: 'key-1' });
    expect(document.querySelector('[data-speech-async-result]')?.getAttribute('data-speech-async-state')).toBe('queued');
    expect(screen.getAllByText(/后台配音任务/).length).toBeGreaterThanOrEqual(1);
  });

  it('renders the unknown submission honestly and points to the task list', async () => {
    await renderAsyncPage(async (path, method) => {
      if (path.startsWith('speech/async-syntheses') && method === 'POST') return task({ state: 'submit_unknown', error_code: 'speech_async_submit_unknown', provider_task_id: '' });
      return undefined;
    });
    fireEvent.change(screen.getByLabelText('文本'), { target: { value: 'hello' } });
    fireEvent.click(screen.getByRole('button', { name: '提交后台长文本配音' }));
    await screen.findByText(/提交结果未知：可能已受理、可能已产生费用/);
    expect(screen.getByText(/不要直接重复提交/)).toBeTruthy();
    expect(document.querySelector('[data-speech-async-state]')?.getAttribute('data-speech-async-state')).toBe('submit_unknown');
  });
});

describe('background task list and detail', () => {
  it('renders durable task rows, states and fees without inventing progress', async () => {
    const detail = vi.fn();
    const value = stub();
    (value.api.request as any).mockImplementation(async (path: string) => {
      if (path.startsWith('speech/async-syntheses/req-async-1')) return task({ state: 'succeeded', usage_characters: 7, fee_micro_usd: '7', fee_source: 'provider_receipt', fee_status: 'confirmed' });
      if (path.startsWith('speech/async-syntheses')) return { data: [task(), task({ request_id: 'req-async-2', state: 'submit_unknown', error_code: 'speech_async_submit_unknown' })], next_cursor: null };
      return {};
    });
    (value as any).detail = detail;
    render(
      <ConsoleContext.Provider value={value}>
        <SpeechAsyncTaskList tenant="t1" refreshToken={0} onLog={vi.fn()} />
      </ConsoleContext.Provider>,
    );
    await screen.findByText('已受理/排队中');
    expect(screen.getByText(/提交结果未知/)).toBeTruthy();
    expect(screen.getAllByText('未知').length).toBeGreaterThanOrEqual(2);
    fireEvent.click(screen.getAllByRole('button', { name: '详情' })[0]);
    await waitFor(() => expect(detail).toHaveBeenCalled());
    expect(String(detail.mock.calls[0][0])).toContain('req-async-1');
  });

  it('shows the empty state instead of demo tasks', async () => {
    const value = stub();
    (value.api.request as any).mockImplementation(async () => ({ data: [], next_cursor: null }));
    render(
      <ConsoleContext.Provider value={value}>
        <SpeechAsyncTaskList tenant="t1" refreshToken={0} onLog={vi.fn()} />
      </ConsoleContext.Provider>,
    );
    await screen.findByText(/暂无后台配音任务/);
  });

  it('plays and downloads the product-owned audio from the detail', async () => {
    const value = stub();
    value.api.download = vi.fn(async () => new Blob([new Uint8Array([0xff, 0xfb, 1])], { type: 'audio/mpeg' }));
    const onLog = vi.fn();
    render(
      <ConsoleContext.Provider value={value}>
        <SpeechAsyncDetail
          value={task({ state: 'succeeded', audio_state: 'ready', usage_characters: 7, fee_micro_usd: '7', fee_source: 'provider_receipt', retained_until: '2026-12-04T12:00:00Z' })}
          onLog={onLog}
        />
      </ConsoleContext.Provider>,
    );
    const player = document.querySelector('[data-speech-async-audio]') as HTMLAudioElement;
    expect(player.getAttribute('src')).toBe('/admin/api/speech/async-syntheses/req-async-1/audio?tenant=t1');
    fireEvent.click(screen.getByRole('button', { name: '下载 MP3' }));
    await waitFor(() => expect(value.api.download).toHaveBeenCalledWith('speech/async-syntheses/req-async-1/audio?download=1&tenant=t1'));
    fireEvent.click(screen.getByRole('button', { name: '在调用日志中核对' }));
    expect(onLog).toHaveBeenCalledWith('req-async-1');
  });

  it('does not offer audio for an unknown submission and explains the next step', () => {
    render(
      <ConsoleContext.Provider value={stub()}>
        <SpeechAsyncDetail value={task({ state: 'submit_unknown', error_code: 'speech_async_submit_unknown' })} onLog={vi.fn()} />
      </ConsoleContext.Provider>,
    );
    expect(document.querySelector('[data-speech-async-audio]')).toBeNull();
    expect(screen.getAllByText(/提交结果未知/).length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText(/原文不保存/)).toBeTruthy();
  });
});
