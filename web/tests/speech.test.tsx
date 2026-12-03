import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { SpeechPage } from '../src/features/speech';
import { ConsoleContext, type ConsoleContextValue } from '../src/shared/context';
import { ConsoleError } from '../src/shared/errors';

// 离线复现语音合成页：目录 kind/费率过滤、Key 投影、音色查询、字符计数、
// 本地边界与提交头。全部 HTTP 走 ApiClient 桩，不注入演示音色。

const catalog = [
  { alias: 'voice-a', enabled: true, kind: 'speech', tenant_character_rate: 1000000 },
  { alias: 'voice-unpriced', enabled: true, kind: 'speech', tenant_character_rate: null },
  { alias: 'chat-b', enabled: true, kind: 'chat', tenant_character_rate: null },
];
const keys = [
  { id: 'key-1', name: '语音 Key', hint: 'mr_controlled', usable: true, speech_models: ['voice-a', 'voice-unpriced'] },
  { id: 'key-2', name: '停用 Key', hint: 'mr_off', usable: false, speech_models: ['voice-a'] },
];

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
    if (path.startsWith('speech/voices')) return { alias: 'voice-a', voices: [{ voice_id: 'male-qn-qingse', voice_name: '青涩青年音色' }], fetched_at: '2026-12-03T12:00:00Z', cached: false };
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
    fireEvent.click(screen.getByRole('button', { name: '生成语音' }));
    expect(await screen.findByText(/文本超过 10000 个字符上限/)).toBeTruthy();
    expect((value.api.request as any).mock.calls.some((call: any[]) => String(call[0]).startsWith('speech/syntheses'))).toBe(false);
  });

  it('submits with the public key header and renders playback and ledger link', async () => {
    const value = await ready();
    const result = {
      request_id: 'req-speech-1',
      state: 'success',
      voice_id: 'male-qn-qingse',
      voice_name: '青涩青年音色',
      usage_unit: 'characters',
      usage_characters: 6,
      audio_state: 'ready',
      retained_until: '2026-12-04T12:00:00Z',
      fee_micro_usd: '6',
      cost_micro_usd: '3',
      fee_status: 'confirmed',
    };
    (value.api.request as any).mockImplementation(async (path: string) => (String(path).startsWith('speech/voices') ? { alias: 'voice-a', voices: [{ voice_id: 'male-qn-qingse', voice_name: '青涩青年音色' }], fetched_at: '2026-12-03T12:00:00Z', cached: false } : result));
    fireEvent.change(screen.getByLabelText('文本'), { target: { value: '你好世界！' } });
    fireEvent.click(screen.getByRole('button', { name: '生成语音' }));
    await screen.findByText('req-speech-1');
    const call = (value.api.request as any).mock.calls.find((entry: any[]) => String(entry[0]).startsWith('speech/syntheses'));
    expect(call[0]).toBe('speech/syntheses?tenant=t1');
    expect(call[1]).toBe('POST');
    expect(call[4]).toEqual({ keyID: 'key-1' });
    expect(call[2].voice_id).toBe('male-qn-qingse');
    const player = document.querySelector('[data-speech-audio]') as HTMLAudioElement;
    expect(player.getAttribute('src')).toBe('/admin/api/speech/syntheses/req-speech-1/audio?tenant=t1');
    expect(screen.getByText('6')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '在调用日志核对' }));
    expect(value.setFilters).toHaveBeenCalledWith({ request_id: 'req-speech-1' });
    expect(value.navigate).toHaveBeenCalledWith('records');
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
    expect((screen.getByRole('button', { name: '生成语音' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('distinguishes an empty voice catalogue from a provider failure and retries', async () => {
    const value = stub();
    const voices = { alias: 'voice-a', voices: [{ voice_id: 'male-qn-qingse', voice_name: '青涩青年音色' }], fetched_at: '2026-12-03T12:00:00Z', cached: false };
    let mode: 'empty' | 'fail' | 'ok' = 'empty';
    (value.api.request as any).mockImplementation(async (path: string) => {
      if (String(path).startsWith('speech/voices')) {
        if (mode === 'empty') return { alias: 'voice-a', voices: [], fetched_at: '2026-12-03T12:00:00Z', cached: false };
        if (mode === 'fail') throw new ConsoleError('provider_auth_failed', 502);
        return voices;
      }
      return {};
    });
    render(
      <ConsoleContext.Provider value={value}>
        <SpeechPage />
      </ConsoleContext.Provider>,
    );
    // An empty list is an explicit empty state, never a placeholder voice, and
    // the form stays disabled until a real voice exists.
    await screen.findByText('上游未返回系统音色');
    const submit = screen.getByRole('button', { name: '生成语音' }) as HTMLButtonElement;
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

  it('shows expired guidance and withholds audio for an expired retained result', async () => {
    const value = await ready();
    (value.api.request as any).mockImplementation(async (path: string) => {
      if (String(path).startsWith('speech/voices')) return { alias: 'voice-a', voices: [{ voice_id: 'male-qn-qingse', voice_name: '青涩青年音色' }], fetched_at: '2026-12-03T12:00:00Z', cached: false };
      return {
        request_id: 'req-expired',
        state: 'success',
        voice_id: 'male-qn-qingse',
        usage_characters: 6,
        audio_state: 'expired',
        retained_until: null,
        fee_micro_usd: '6',
        cost_micro_usd: '3',
        fee_status: 'confirmed',
      };
    });
    fireEvent.change(screen.getByLabelText('文本'), { target: { value: '你好世界！' } });
    fireEvent.click(screen.getByRole('button', { name: '生成语音' }));
    await screen.findByText('音频已过期，请重新生成');
    expect(screen.getByText('req-expired')).toBeTruthy();
    expect(document.querySelector('[data-speech-audio]')).toBeNull();
    expect(screen.queryByRole('button', { name: '下载 MP3' })).toBeNull();
    // The ledger entry is still reachable for the expired request.
    fireEvent.click(screen.getByRole('button', { name: '在调用日志核对' }));
    expect(value.setFilters).toHaveBeenCalledWith({ request_id: 'req-expired' });
  });

  it('clears the previous result when the tenant changes', async () => {
    const value = stub();
    const { rerender } = render(
      <ConsoleContext.Provider value={value}>
        <SpeechPage />
      </ConsoleContext.Provider>,
    );
    await screen.findByLabelText('系统音色');
    await waitFor(() => expect((screen.getByLabelText('系统音色') as HTMLSelectElement).value).toBe('male-qn-qingse'));
    (value.api.request as any).mockImplementation(async (path: string) => {
      if (String(path).startsWith('speech/voices')) return { alias: 'voice-a', voices: [{ voice_id: 'male-qn-qingse', voice_name: '青涩青年音色' }], fetched_at: '2026-12-03T12:00:00Z', cached: false };
      return { request_id: 'req-tenant', state: 'success', usage_characters: 4, audio_state: 'ready', retained_until: '2026-12-04T12:00:00Z', fee_micro_usd: '4', cost_micro_usd: '2', fee_status: 'confirmed', voice_id: 'male-qn-qingse' };
    });
    fireEvent.change(screen.getByLabelText('文本'), { target: { value: '你好世界！' } });
    fireEvent.click(screen.getByRole('button', { name: '生成语音' }));
    await screen.findByText('req-tenant');
    rerender(
      <ConsoleContext.Provider value={{ ...value, tenant: 't2' } as ConsoleContextValue}>
        <SpeechPage />
      </ConsoleContext.Provider>,
    );
    await waitFor(() => expect(screen.queryByText('req-tenant')).toBeNull());
    expect(value.tenantPath).toHaveBeenCalledWith('keys');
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
      if (String(path).startsWith('speech/syntheses')) {
        return Promise.resolve({ request_id: 'req-stale', state: 'success', usage_characters: 4, audio_state: 'ready', retained_until: '2026-12-04T12:00:00Z', fee_micro_usd: '4', cost_micro_usd: '2', fee_status: 'confirmed', voice_id: 'male-qn-qingse' });
      }
      return Promise.resolve({});
    });
    render(
      <ConsoleContext.Provider value={value}>
        <SpeechPage />
      </ConsoleContext.Provider>,
    );
    await waitFor(() => expect(pending.length).toBe(1));
    pending[0]({ alias: 'voice-a', voices: [{ voice_id: 'male-qn-qingse', voice_name: '青涩青年音色' }], fetched_at: '2026-12-03T12:00:00Z', cached: false });
    const modelSelect = screen.getByLabelText('语音模型') as HTMLSelectElement;
    const voiceSelect = screen.getByLabelText('系统音色') as HTMLSelectElement;
    await waitFor(() => expect(voiceSelect.value).toBe('male-qn-qingse'));
    fireEvent.change(screen.getByLabelText('文本'), { target: { value: '你好世界！' } });
    fireEvent.click(screen.getByRole('button', { name: '生成语音' }));
    await screen.findByText('req-stale');
    // Switching the model clears the previous result before the new voices load.
    fireEvent.change(modelSelect, { target: { value: 'voice-b' } });
    await waitFor(() => expect(screen.queryByText('req-stale')).toBeNull());
    await waitFor(() => expect(pending.length).toBe(2));
    // Switch back while voice-b's request is still in flight.
    fireEvent.change(modelSelect, { target: { value: 'voice-a' } });
    await waitFor(() => expect(pending.length).toBe(3));
    pending[1]({ alias: 'voice-b', voices: [{ voice_id: 'female-shaonv', voice_name: '少女音色' }], fetched_at: '2026-12-03T12:00:00Z', cached: false });
    await waitFor(() => expect(screen.queryByText(/少女音色/)).toBeNull());
    pending[2]({ alias: 'voice-a', voices: [{ voice_id: 'male-qn-qingse', voice_name: '青涩青年音色' }], fetched_at: '2026-12-03T12:00:00Z', cached: false });
    await waitFor(() => expect(voiceSelect.value).toBe('male-qn-qingse'));
  });
});
