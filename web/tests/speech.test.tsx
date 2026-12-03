import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SpeechPage } from '../src/features/speech';
import { ConsoleContext, type ConsoleContextValue } from '../src/shared/context';
import { ConsoleError } from '../src/shared/errors';

// 离线复现流式朗读页：目录 kind/费率过滤、Key 投影、音色查询、字符计数、
// 本地边界、流式受理、自动播放拒绝、停止与终态回读。全部 HTTP 走 ApiClient
// 桩；媒体元素由 HTMLMediaElement 桩代替，不注入演示音色或假音频。

const catalog = [
  { alias: 'voice-a', enabled: true, kind: 'speech', tenant_character_rate: 1000000 },
  { alias: 'voice-unpriced', enabled: true, kind: 'speech', tenant_character_rate: null },
  { alias: 'chat-b', enabled: true, kind: 'chat', tenant_character_rate: null },
];
const keys = [
  { id: 'key-1', name: '语音 Key', hint: 'mr_controlled', usable: true, speech_models: ['voice-a', 'voice-unpriced'] },
  { id: 'key-2', name: '停用 Key', hint: 'mr_off', usable: false, speech_models: ['voice-a'] },
];
const voiceListing = { alias: 'voice-a', voices: [{ voice_id: 'male-qn-qingse', voice_name: '青涩青年音色' }], fetched_at: '2026-12-03T12:00:00Z', cached: false };

function accepted(requestID = 'req-stream-1') {
  return {
    request_id: requestID,
    state: 'started',
    stream_url: `speech/syntheses/${requestID}/stream`,
    expires_at: '2026-12-03T12:00:15Z',
    voice_id: 'male-qn-qingse',
    voice_name: '青涩青年音色',
    usage_unit: 'characters',
    usage_characters: null,
    audio_state: 'none',
    audio_format: 'mp3',
    audio_bytes: 0,
    fee_status: 'pending',
    text_characters: 5,
    confirmed_characters: 0,
    fee_micro_usd: null,
    cost_micro_usd: null,
    error_code: '',
  };
}

function completed(requestID = 'req-stream-1') {
  return {
    request_id: requestID,
    state: 'success',
    voice_id: 'male-qn-qingse',
    voice_name: '青涩青年音色',
    usage_unit: 'characters',
    usage_characters: 5,
    audio_state: 'ready',
    retained_until: '2026-12-04T12:00:00Z',
    fee_status: 'confirmed',
    text_characters: 5,
    confirmed_characters: 5,
    fee_micro_usd: '5',
    cost_micro_usd: '3',
    error_code: '',
  };
}

function stopped(overrides: Record<string, any> = {}) {
  return {
    request_id: 'req-stream-1',
    state: 'stopped',
    voice_id: 'male-qn-qingse',
    voice_name: '青涩青年音色',
    usage_characters: null,
    audio_state: 'none',
    fee_status: 'pending',
    text_characters: 5,
    confirmed_characters: 0,
    fee_micro_usd: null,
    cost_micro_usd: null,
    error_code: 'stream_stopped',
    ...overrides,
  };
}

function stub() {
  const value = {
    collection: vi.fn(async (path: string) => (path.includes('keys') ? keys : catalog)),
    scoped: vi.fn((path: string) => `${path}${path.includes('?') ? '&' : '?'}tenant=t1`),
    tenantPath: vi.fn((path: string) => `tenants/t1/${path}`),
    api: { request: vi.fn(), download: vi.fn(), url: vi.fn((path: string) => '/admin/api/' + path) },
    notice: vi.fn(),
    navigate: vi.fn(),
    setFilters: vi.fn(),
    user: { id: 'user-1', account: 'admin', platform: true },
    tenant: 't1',
    filters: {},
  } as unknown as ConsoleContextValue;
  value.api.request = vi.fn(async (path: string) => {
    if (path.startsWith('speech/voices')) return voiceListing;
    if (path.startsWith('speech/syntheses?') || path.startsWith('speech/syntheses?')) return accepted();
    return {};
  });
  return value;
}

async function ready() {
  const value = stub();
  render(
    <ConsoleContext.Provider value={value}>
      <SpeechPage />
    </ConsoleContext.Provider>,
  );
  await screen.findByLabelText('系统音色');
  await waitFor(() => expect(value.api.request).toHaveBeenCalledWith(expect.stringContaining('speech/voices')));
  await waitFor(() => expect((screen.getByLabelText('系统音色') as HTMLSelectElement).value).toBe('male-qn-qingse'));
  return value;
}

function submitText() {
  fireEvent.change(screen.getByLabelText('文本'), { target: { value: '你好世界！' } });
  fireEvent.click(screen.getByRole('button', { name: '生成并朗读' }));
}

function synthesisPosts(value: ConsoleContextValue): any[] {
  return (value.api.request as any).mock.calls.filter((call: any[]) => String(call[0]).startsWith('speech/syntheses?'));
}

let playMock: any;
let pauseMock: any;
let loadMock: any;

beforeEach(() => {
  playMock = vi.spyOn(HTMLMediaElement.prototype, 'play').mockImplementation(() => Promise.resolve());
  pauseMock = vi.spyOn(HTMLMediaElement.prototype, 'pause').mockImplementation(() => undefined);
  loadMock = vi.spyOn(HTMLMediaElement.prototype, 'load').mockImplementation(() => undefined);
});

afterEach(() => {
  playMock?.mockRestore();
  pauseMock?.mockRestore();
  loadMock?.mockRestore();
});

describe('speech page', () => {
  it('lists only usable speech keys and priced models and queries real voices', async () => {
    const value = await ready();
    const keySelect = screen.getByLabelText('本次使用的 Key') as HTMLSelectElement;
    expect([...keySelect.options].map(option => option.textContent)).toEqual(['语音 Key（mr_controlled）']);
    const modelSelect = screen.getByLabelText('语音模型') as HTMLSelectElement;
    expect([...modelSelect.options].map(option => option.value)).toEqual(['voice-a', 'voice-unpriced']);
    expect([...modelSelect.options].map(option => option.textContent)).toContain('voice-unpriced（未定价）');
    expect(screen.getByText(/青涩青年音色（male-qn-qingse）/)).toBeTruthy();
    expect(value.tenantPath).toHaveBeenCalledWith('keys');
  });

  it('counts code points including emoji and rejects over-limit locally', async () => {
    const value = await ready();
    const text = screen.getByLabelText('文本') as HTMLTextAreaElement;
    fireEvent.change(text, { target: { value: '😀😀' } });
    expect(screen.getByText('2', { selector: '[data-speech-char-count]' })).toBeTruthy();
    fireEvent.change(text, { target: { value: '字'.repeat(10001) } });
    fireEvent.click(screen.getByRole('button', { name: '生成并朗读' }));
    expect(await screen.findByText(/文本超过 10000 个字符上限/)).toBeTruthy();
    expect(synthesisPosts(value)).toHaveLength(0);
  });

  it('accepts a streamed generation, plays before completion and reads back the terminal receipt', async () => {
    const value = await ready();
    (value.api.request as any).mockImplementation(async (path: string) => {
      if (String(path).startsWith('speech/voices')) return voiceListing;
      if (String(path).startsWith('speech/syntheses?')) return accepted();
      if (String(path).startsWith('speech/syntheses/req-stream-1')) return completed();
      return {};
    });
    submitText();
    await screen.findByText('req-stream-1');
    const call = synthesisPosts(value)[0];
    expect(call[0]).toBe('speech/syntheses?tenant=t1');
    expect(call[1]).toBe('POST');
    expect(call[4]).toEqual({ keyID: 'key-1' });
    expect(call[2].stream).toBe(true);
    expect(call[2].voice_id).toBe('male-qn-qingse');
    const player = document.querySelector('[data-speech-audio]') as HTMLAudioElement;
    expect(player.getAttribute('src')).toBe('/admin/api/speech/syntheses/req-stream-1/stream?tenant=t1');
    expect(playMock).toHaveBeenCalled();
    // playing is the first-play proxy; it moves the page to generating before
    // any terminal receipt exists.
    fireEvent.playing(player);
    expect(await screen.findByText('正在生成并播放…')).toBeTruthy();
    expect(screen.getAllByText('未知（待上游回执）').length).toBeGreaterThanOrEqual(1);
    expect(screen.getByRole('button', { name: '停止朗读' })).toBeTruthy();
    // The 2s read-back observes success and renders the confirmed receipt.
    await waitFor(() => expect(screen.getByText('已完成')).toBeTruthy(), { timeout: 6000 });
    expect((document.querySelector('[data-speech-usage]') as HTMLElement).textContent).toBe('5');
    expect(screen.getByText('0.000005 USD')).toBeTruthy();
    expect(screen.getByRole('button', { name: '下载 MP3' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '从头试听' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '在调用日志核对' }));
    expect(value.setFilters).toHaveBeenCalledWith({ request_id: 'req-stream-1' });
    expect(value.navigate).toHaveBeenCalledWith('records');
  });

  it('offers an explicit play button when autoplay is rejected without a second request', async () => {
    const value = await ready();
    (value.api.request as any).mockImplementation(async (path: string) => {
      if (String(path).startsWith('speech/voices')) return voiceListing;
      if (String(path).startsWith('speech/syntheses?')) return accepted();
      return stopped();
    });
    playMock.mockRejectedValueOnce(new DOMException('blocked', 'NotAllowedError'));
    submitText();
    const button = await screen.findByRole('button', { name: '开始播放' });
    expect(screen.getAllByText(/浏览器已阻止自动播放/).length).toBeGreaterThanOrEqual(1);
    const player = document.querySelector('[data-speech-audio]') as HTMLAudioElement;
    const source = player.getAttribute('src');
    fireEvent.click(button);
    expect(playMock.mock.calls.length).toBeGreaterThanOrEqual(2);
    expect(document.querySelector('[data-speech-audio]')?.getAttribute('src')).toBe(source);
    expect(synthesisPosts(value)).toHaveLength(1);
  });

  it('submits once on a double click and stops once on a double stop', async () => {
    const value = await ready();
    (value.api.request as any).mockImplementation(async (path: string) => {
      if (String(path).startsWith('speech/voices')) return voiceListing;
      if (String(path).startsWith('speech/syntheses?')) return accepted();
      if (String(path).includes('/stop')) return stopped();
      return stopped();
    });
    submitText();
    fireEvent.click(screen.getByRole('button', { name: '生成并朗读' }));
    await screen.findByText('req-stream-1');
    expect(synthesisPosts(value)).toHaveLength(1);
    const stopButton = screen.getByRole('button', { name: '停止朗读' });
    fireEvent.click(stopButton);
    fireEvent.click(stopButton);
    await waitFor(() => expect(screen.getByText('已停止')).toBeTruthy());
    const stops = (value.api.request as any).mock.calls.filter((call: any[]) => String(call[0]).includes('/stop'));
    expect(stops).toHaveLength(1);
    expect(document.querySelector('[data-speech-audio]')).toBeNull();
    expect(screen.getAllByText('未知（待确认）').length).toBeGreaterThanOrEqual(1);
    // A new generation after stopping is accepted again with a new operation.
    (value.api.request as any).mockImplementation(async (path: string) => {
      if (String(path).startsWith('speech/voices')) return voiceListing;
      if (String(path).startsWith('speech/syntheses?')) return accepted('req-stream-2');
      if (String(path).includes('/stop')) return stopped();
      return completed('req-stream-2');
    });
    fireEvent.click(screen.getByRole('button', { name: '生成并朗读' }));
    await screen.findByText('req-stream-2');
    const posts = synthesisPosts(value);
    expect(posts).toHaveLength(2);
    expect(posts[0][3]).not.toBe(posts[1][3]);
  });

  it('stops the upstream and shows a correction when the media element fails', async () => {
    const value = await ready();
    (value.api.request as any).mockImplementation(async (path: string) => {
      if (String(path).startsWith('speech/voices')) return voiceListing;
      if (String(path).startsWith('speech/syntheses?')) return accepted();
      if (String(path).includes('/stop')) return stopped();
      return accepted();
    });
    submitText();
    await screen.findByText('req-stream-1');
    const player = document.querySelector('[data-speech-audio]') as HTMLAudioElement;
    await act(async () => {
      fireEvent.error(player);
    });
    await waitFor(() => expect(screen.getByText('失败')).toBeTruthy());
    const stops = (value.api.request as any).mock.calls.filter((call: any[]) => String(call[0]).includes('/stop'));
    expect(stops).toHaveLength(1);
    expect(screen.getByText(/上游在完成前中断了音频流/)).toBeTruthy();
  });

  it('shows a readable failure and retries with a new operation id', async () => {
    const value = await ready();
    (value.api.request as any).mockImplementation(async (path: string) => {
      if (String(path).startsWith('speech/voices')) return voiceListing;
      throw new ConsoleError('provider_content_rejected', 502);
    });
    submitText();
    await screen.findByText(/上游拒绝了当前文本/);
    expect(screen.queryByText('req-stream-1')).toBeNull();
    (value.api.request as any).mockImplementation(async (path: string) => {
      if (String(path).startsWith('speech/voices')) return voiceListing;
      if (String(path).startsWith('speech/syntheses?')) return accepted('req-stream-2');
      return accepted();
    });
    fireEvent.click(screen.getByRole('button', { name: '生成并朗读' }));
    await screen.findByText('req-stream-2');
    const posts = synthesisPosts(value);
    expect(posts).toHaveLength(2);
    expect(posts[0][3]).not.toBe(posts[1][3]);
  });

  it('shows the blocked state when no speech model is authorized', async () => {
    const value = stub();
    (value.collection as any).mockImplementation(async (path: string) => (path.includes('keys') ? [] : [catalog[1]]));
    render(
      <ConsoleContext.Provider value={value}>
        <SpeechPage />
      </ConsoleContext.Provider>,
    );
    await screen.findByText(/待配置：尚无你获准的语音模型/);
    expect((screen.getByRole('button', { name: '生成并朗读' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('distinguishes an empty voice catalogue from a provider failure and retries', async () => {
    const value = stub();
    let mode: 'empty' | 'fail' | 'ok' = 'empty';
    (value.api.request as any).mockImplementation(async (path: string) => {
      if (String(path).startsWith('speech/voices')) {
        if (mode === 'empty') return { alias: 'voice-a', voices: [], fetched_at: '2026-12-03T12:00:00Z', cached: false };
        if (mode === 'fail') throw new ConsoleError('provider_auth_failed', 502);
        return voiceListing;
      }
      return {};
    });
    render(
      <ConsoleContext.Provider value={value}>
        <SpeechPage />
      </ConsoleContext.Provider>,
    );
    await screen.findByText('上游未返回系统音色');
    const submit = screen.getByRole('button', { name: '生成并朗读' }) as HTMLButtonElement;
    expect(submit.disabled).toBe(true);
    mode = 'fail';
    fireEvent.click(screen.getByRole('button', { name: '重新查询音色' }));
    await screen.findByText(/上游鉴权失败，请联系运营者检查凭据配置/);
    expect(submit.disabled).toBe(true);
    mode = 'ok';
    fireEvent.click(screen.getByRole('button', { name: '重新查询音色' }));
    await waitFor(() => expect((screen.getByLabelText('系统音色') as HTMLSelectElement).value).toBe('male-qn-qingse'));
    expect(submit.disabled).toBe(false);
  });

  it('clears the result and disconnects media when the tenant changes', async () => {
    const value = stub();
    const { rerender } = render(
      <ConsoleContext.Provider value={value}>
        <SpeechPage />
      </ConsoleContext.Provider>,
    );
    await screen.findByLabelText('系统音色');
    await waitFor(() => expect((screen.getByLabelText('系统音色') as HTMLSelectElement).value).toBe('male-qn-qingse'));
    submitText();
    await screen.findByText('req-stream-1');
    expect(document.querySelector('[data-speech-audio]')).not.toBeNull();
    rerender(
      <ConsoleContext.Provider value={{ ...value, tenant: 't2' } as ConsoleContextValue}>
        <SpeechPage />
      </ConsoleContext.Provider>,
    );
    await waitFor(() => expect(screen.queryByText('req-stream-1')).toBeNull());
    expect(pauseMock).toHaveBeenCalled();
    expect(document.querySelector('[data-speech-audio]')).toBeNull();
  });

  it('clears stale voices and ignores a late response when the model changes', async () => {
    const models = [
      { alias: 'voice-a', enabled: true, kind: 'speech', tenant_character_rate: 1000000 },
      { alias: 'voice-b', enabled: true, kind: 'speech', tenant_character_rate: 1000000 },
    ];
    const speechKeys = [{ id: 'key-1', name: '语音 Key', hint: 'mr_controlled', usable: true, speech_models: ['voice-a', 'voice-b'] }];
    const pending: Array<(value: any) => void> = [];
    const value = stub();
    (value.collection as any).mockImplementation(async (path: string) => (path.includes('keys') ? speechKeys : models));
    (value.api.request as any).mockImplementation((path: string) => {
      if (String(path).startsWith('speech/voices')) return new Promise(resolve => pending.push(resolve));
      if (String(path).startsWith('speech/syntheses?')) return Promise.resolve(accepted('req-stale'));
      return Promise.resolve(accepted('req-stale'));
    });
    render(
      <ConsoleContext.Provider value={value}>
        <SpeechPage />
      </ConsoleContext.Provider>,
    );
    await waitFor(() => expect(pending.length).toBe(1));
    pending[0](voiceListing);
    const modelSelect = screen.getByLabelText('语音模型') as HTMLSelectElement;
    const voiceSelect = screen.getByLabelText('系统音色') as HTMLSelectElement;
    await waitFor(() => expect(voiceSelect.value).toBe('male-qn-qingse'));
    submitText();
    await screen.findByText('req-stale');
    fireEvent.change(modelSelect, { target: { value: 'voice-b' } });
    await waitFor(() => expect(screen.queryByText('req-stale')).toBeNull());
    await waitFor(() => expect(pending.length).toBe(2));
    fireEvent.change(modelSelect, { target: { value: 'voice-a' } });
    await waitFor(() => expect(pending.length).toBe(3));
    pending[1]({ alias: 'voice-b', voices: [{ voice_id: 'female-shaonv', voice_name: '少女音色' }], fetched_at: '2026-12-03T12:00:00Z', cached: false });
    await waitFor(() => expect(screen.queryByText(/少女音色/)).toBeNull());
    pending[2](voiceListing);
    await waitFor(() => expect(voiceSelect.value).toBe('male-qn-qingse'));
  });
});
