import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SpeechCloneSection } from '../src/features/speech-clone';
import { SpeechPage } from '../src/features/speech';
import { ConsoleContext, type ConsoleContextValue } from '../src/shared/context';

// 专属音色区域的离线验收：空态、记录投影、删除/核对操作，以及朗读页在
// “我的专属音色”来源下改用同步生成（stream=false）并携带所选 voice_id。

const cloneRecord = {
  request_id: 'clone-req-1',
  state: 'ready',
  alias: 'voice-a',
  display_name: '我的音色',
  voice_id: 'mrvc0123456789abcdef012345',
  provider_model: 'speech-2.8-hd',
  upstream_id: 1,
  sample_format: 'wav',
  sample_duration_ms: 10000,
  sample_bytes: 80044,
  demo_text_characters: 6,
  demo_state: 'ready',
  demo_bytes: 8,
  usage_characters: 5,
  confirmed_characters: 5,
  fee_status: 'confirmed',
  fee_source: 'provider_receipt',
  fee_micro_usd: '5',
  cost_micro_usd: '3',
  sample_file_state: 'pending',
  error_code: '',
  created_at: '2026-12-03T12:00:00Z',
};

function context(overrides: Partial<ConsoleContextValue> = {}): any {
  const value: any = {
    collection: vi.fn(async (path: string) => (path.includes('keys') ? [{ id: 'key-1', name: '语音 Key', hint: 'mr_x', usable: true, speech_models: ['voice-a'] }] : [{ alias: 'voice-a', enabled: true, kind: 'speech', tenant_character_rate: 1000000, speech_clone_enabled: true }])),
    scoped: vi.fn((path: string) => `${path}${path.includes('?') ? '&' : '?'}tenant=t1`),
    tenantPath: vi.fn((path: string) => `tenants/t1/${path}`),
    api: {
      request: vi.fn(async (path: string) => {
        if (path.startsWith('speech/clones/voices')) return { voices: [{ voice_id: cloneRecord.voice_id, display_name: cloneRecord.display_name, alias: 'voice-a', state: 'ready', demo_state: 'ready', created_at: cloneRecord.created_at }] };
        if (path.startsWith('speech/voices')) return { alias: 'voice-a', voices: [{ voice_id: 'male-qn-qingse', voice_name: '系统音色' }], fetched_at: '2026-12-03T12:00:00Z', cached: false };
        if (path.startsWith('speech/clones?')) return { data: [cloneRecord], next_cursor: null };
        if (path.startsWith('speech/syntheses?')) return { request_id: 'synth-1', state: 'success', voice_id: cloneRecord.voice_id, usage_characters: 5, audio_state: 'ready', confirmed_characters: 5, fee_micro_usd: '5', cost_micro_usd: '3' };
        return {};
      }),
      upload: vi.fn(async () => ({ request_id: 'clone-req-2', state: 'accepted', voice_id: 'mrvcabcdefabcdefabcdefabcd' })),
      download: vi.fn(),
      url: vi.fn((path: string) => '/admin/api/' + path),
    },
    notice: vi.fn(),
    detail: vi.fn(),
    navigate: vi.fn(),
    setFilters: vi.fn(),
    user: { id: 'user-1', account: 'admin', platform: true },
    tenant: 't1',
    filters: {},
  };
  return { ...value, ...overrides };
}

beforeEach(() => {
  vi.spyOn(HTMLMediaElement.prototype, 'play').mockImplementation(() => Promise.resolve());
  vi.spyOn(HTMLMediaElement.prototype, 'pause').mockImplementation(() => undefined);
  vi.spyOn(HTMLMediaElement.prototype, 'load').mockImplementation(() => undefined);
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe('speech clone section', () => {
  it('shows the real empty state and disables creation when the model has no clone capability', async () => {
    const c = context();
    (c.api.request as any).mockImplementation(async (path: string) => {
      if (path.startsWith('speech/clones?')) return { data: [], next_cursor: null };
      return {};
    });
    render(
      <ConsoleContext.Provider value={c}>
        <SpeechCloneSection tenant="t1" alias="voice-a" keyID="key-1" models={[{ alias: 'voice-a', speech_clone_enabled: false }]} keys={[{ id: 'key-1', usable: true, speech_models: ['voice-a'] }]} refreshToken={0} />
      </ConsoleContext.Provider>,
    );
    expect(await screen.findByText(/未开启声音复刻/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '创建专属音色' })).toBeDisabled();
  });

  it('projects only the creator rows and exposes detail/delete/check actions', async () => {
    const c = context();
    render(
      <ConsoleContext.Provider value={c}>
        <SpeechCloneSection tenant="t1" alias="voice-a" keyID="key-1" models={[{ alias: 'voice-a', speech_clone_enabled: true }]} keys={[{ id: 'key-1', usable: true, speech_models: ['voice-a'] }]} refreshToken={0} />
      </ConsoleContext.Provider>,
    );
    const row = await screen.findByText(cloneRecord.voice_id);
    expect(row).toBeInTheDocument();
    expect(screen.getByText('我的音色')).toBeInTheDocument();
    expect((c.api.request as any).mock.calls.some((call: any[]) => String(call[0]).startsWith('speech/clones?tenant=t1'))).toBe(true);
    fireEvent.click(screen.getByRole('button', { name: '删除' }));
    // window.confirm is stubbed by jsdom's default false; the action must not
    // fire without confirmation.
    expect((c.api.request as any).mock.calls.some((call: any[]) => String(call[0]).includes('/deletion'))).toBe(false);
  });

  it('keeps a created voice usable when the preview is unavailable', async () => {
    const unavailable = { ...cloneRecord, request_id: 'clone-req-4', demo_state: 'unavailable', demo_error: 'speech_clone_demo_unavailable' };
    const c = context();
    (c.api.request as any).mockImplementation(async (path: string) => {
      if (path.startsWith('speech/clones/voices')) return { voices: [{ voice_id: unavailable.voice_id, display_name: unavailable.display_name, alias: 'voice-a', state: 'ready', demo_state: 'unavailable', created_at: unavailable.created_at }] };
      if (path.startsWith('speech/clones?')) return { data: [unavailable], next_cursor: null };
      return {};
    });
    const useVoice = vi.fn();
    render(
      <ConsoleContext.Provider value={c}>
        <SpeechCloneSection tenant="t1" alias="voice-a" keyID="key-1" models={[{ alias: 'voice-a', speech_clone_enabled: true }]} keys={[{ id: 'key-1', usable: true, speech_models: ['voice-a'] }]} refreshToken={0} onUseVoice={useVoice} />
      </ConsoleContext.Provider>,
    );
    expect(await screen.findByText(/音色已创建，试听暂不可用/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '试听不可用' })).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: '用此音色同步朗读' }));
    expect(useVoice).toHaveBeenCalledWith(unavailable.voice_id);
  });

  it('renders a failed creation with the corrective reason and never hides unknown fees', async () => {
    const failed = { ...cloneRecord, request_id: 'clone-req-3', state: 'creation_unknown', fee_micro_usd: null, fee_source: 'unknown', error_code: 'speech_clone_creation_unknown', demo_state: 'unavailable' };
    const c = context();
    (c.api.request as any).mockImplementation(async (path: string) => {
      if (path.startsWith('speech/clones/voices')) return { voices: [] };
      if (path.startsWith('speech/clones?')) return { data: [failed], next_cursor: null };
      return {};
    });
    render(
      <ConsoleContext.Provider value={c}>
        <SpeechCloneSection tenant="t1" alias="voice-a" keyID="key-1" models={[{ alias: 'voice-a', speech_clone_enabled: true }]} keys={[{ id: 'key-1', usable: true, speech_models: ['voice-a'] }]} refreshToken={0} />
      </ConsoleContext.Provider>,
    );
    expect(await screen.findByText('创建结果未知')).toBeInTheDocument();
    expect(screen.getByText('未知 / 待确认')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '只读核对' })).toBeInTheDocument();
  });
});

describe('speech page cloned source', () => {
  it('recovers from an unavailable preview into a synchronous read with the same voice', async () => {
    const unavailable = { ...cloneRecord, request_id: 'clone-req-5', demo_state: 'unavailable', demo_error: 'speech_clone_demo_unavailable' };
    const c = context();
    (c.api.request as any).mockImplementation(async (path: string) => {
      if (path.startsWith('speech/clones/voices')) return { voices: [{ voice_id: unavailable.voice_id, display_name: unavailable.display_name, alias: 'voice-a', state: 'ready', demo_state: 'unavailable', created_at: unavailable.created_at }] };
      if (path.startsWith('speech/voices')) return { alias: 'voice-a', voices: [{ voice_id: 'male-qn-qingse', voice_name: '系统音色' }], fetched_at: '2026-12-03T12:00:00Z', cached: false };
      if (path.startsWith('speech/clones?')) return { data: [unavailable], next_cursor: null };
      if (path.startsWith('speech/syntheses?')) return { request_id: 'synth-2', state: 'success', voice_id: unavailable.voice_id, usage_characters: 5, audio_state: 'ready', confirmed_characters: 5, fee_micro_usd: '5', cost_micro_usd: '3' };
      return {};
    });
    render(
      <ConsoleContext.Provider value={c}>
        <SpeechPage />
      </ConsoleContext.Provider>,
    );
    fireEvent.click(await screen.findByRole('button', { name: '用此音色同步朗读' }));
    const source = screen.getByRole('radio', { name: /我的专属音色/ }) as HTMLInputElement;
    await waitFor(() => expect(source.checked).toBe(true));
    const select = (await screen.findByRole('combobox', { name: '我的专属音色' })) as HTMLSelectElement;
    await waitFor(() => expect(select.value).toBe(unavailable.voice_id));
    fireEvent.change(screen.getByLabelText('文本'), { target: { value: '试听不可用时改用同步朗读' } });
    fireEvent.click(screen.getByRole('button', { name: '生成并朗读' }));
    await waitFor(() => {
      const posts = (c.api.request as any).mock.calls.filter((call: any[]) => String(call[0]).startsWith('speech/syntheses?'));
      expect(posts.length).toBe(1);
      expect(posts[0][2]).toMatchObject({ voice_id: unavailable.voice_id, stream: false });
    });
  });

  it('submits a synchronous generation with the private voice id', async () => {
    const c = context();
    render(
      <ConsoleContext.Provider value={c}>
        <SpeechPage />
      </ConsoleContext.Provider>,
    );
    fireEvent.click(await screen.findByRole('radio', { name: /我的专属音色/ }));
    const select = (await screen.findByRole('combobox', { name: '我的专属音色' })) as HTMLSelectElement;
    await waitFor(() => expect(select.value).toBe(cloneRecord.voice_id));
    fireEvent.change(screen.getByLabelText('文本'), { target: { value: '另一段不同的文本' } });
    fireEvent.click(screen.getByRole('button', { name: '生成并朗读' }));
    await waitFor(() => {
      const posts = (c.api.request as any).mock.calls.filter((call: any[]) => String(call[0]).startsWith('speech/syntheses?'));
      expect(posts.length).toBe(1);
      expect(posts[0][2]).toMatchObject({ voice_id: cloneRecord.voice_id, stream: false });
    });
  });
});
