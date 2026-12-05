import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SpeechDesignSection } from '../src/features/speech-design';
import { SpeechPage } from '../src/features/speech';
import { ConsoleContext, type ConsoleContextValue } from '../src/shared/context';
import { ConsoleError } from '../src/shared/errors';

// 文字设计音色区域的离线验收：输入边界与计数、空态原因、提交幂等标识、
// 选定只发选定请求、试听只读产品音频端点、费用三态，以及朗读页在“我的设计
// 音色”来源下改用同步生成（stream=false）。

const designVoice = {
  request_id: 'design-req-1',
  voice_id: 'design-voice-1',
  display_name: '我的设计音色',
  alias: 'voice-a',
  upstream_id: 1,
  provider_model: 'speech-2.8-hd',
  state: 'ready',
  demo_state: 'ready',
  demo_audio_path: 'speech/designs/design-req-1/trial',
  fee_status: 'confirmed',
  fee_source: 'provider_receipt',
  fee_micro_usd: '5',
  created_at: '2026-12-04T12:00:00Z',
  selected: true,
};

const designRecord = {
  ...designVoice,
  state: 'ready',
  prompt_characters: 14,
  preview_characters: 8,
  usage_characters: 5,
  preview_fee_status: 'confirmed',
  preview_fee_micro_usd: '5',
  voice_fee_micro_usd: null,
  cost_micro_usd: '3',
  selected: true,
};

function context(overrides: Partial<ConsoleContextValue> = {}): any {
  const value: any = {
    collection: vi.fn(async (path: string) =>
      path.includes('keys')
        ? [{ id: 'key-1', name: '语音 Key', hint: 'mr_x', usable: true, speech_models: ['voice-a'] }]
        : [{ alias: 'voice-a', enabled: true, kind: 'speech', tenant_character_rate: 1000000, speech_design_enabled: true }],
    ),
    scoped: vi.fn((path: string) => `${path}${path.includes('?') ? '&' : '?'}tenant=t1`),
    tenantPath: vi.fn((path: string) => `tenants/t1/${path}`),
    api: {
      request: vi.fn(async (path: string, method: string = 'GET') => {
        if (path.startsWith('speech/designs/available')) {
          return {
            can_design: true,
            reason: '',
            voices: [{ ...designVoice, selected: false }],
            selection: { request_id: 'design-req-1', voice_id: 'design-voice-1', display_name: '我的设计音色', state: 'ready', valid: true, reason: null },
          };
        }
        if (path.startsWith('speech/designs?')) return { data: [designRecord], next_cursor: null };
        if (path.includes('/selection') && method === 'POST') return { ...designVoice, selected: true };
        if (path.startsWith('speech/voices')) return { alias: 'voice-a', voices: [{ voice_id: 'male-qn-qingse', voice_name: '系统音色' }], fetched_at: '2026-12-04T12:00:00Z', cached: false };
        if (path.startsWith('speech/clones/voices')) return { voices: [] };
        if (path.startsWith('speech/clones?')) return { data: [], next_cursor: null };
        if (path.startsWith('speech/syntheses') && method === 'POST') {
          return { request_id: 'synth-design-1', state: 'success', voice_id: 'design-voice-1', usage_characters: 5, audio_state: 'ready', fee_micro_usd: '5', cost_micro_usd: '3' };
        }
        return {};
      }),
      upload: vi.fn(),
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

function renderSection(c: any, props: any = {}) {
  return render(
    <ConsoleContext.Provider value={c}>
      <SpeechDesignSection tenant="t1" alias="voice-a" keyID="key-1" models={[{ alias: 'voice-a', speech_design_enabled: true }]} keys={[{ id: 'key-1', usable: true, speech_models: ['voice-a'] }]} refreshToken={0} {...props} />
    </ConsoleContext.Provider>,
  );
}

describe('speech design section', () => {
  it('shows the real empty state and a specific reason when the model has no design capability', async () => {
    const c = context();
    (c.api.request as any).mockImplementation(async (path: string) => {
      if (path.startsWith('speech/designs/available')) return { can_design: false, reason: 'speech_design_disabled', voices: [], selection: {} };
      if (path.startsWith('speech/designs?')) return { data: [], next_cursor: null };
      return {};
    });
    renderSection(c, { models: [{ alias: 'voice-a', speech_design_enabled: false }] });
    expect(await screen.findByText(/未开启文字设计/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '提交设计' })).toBeDisabled();
  });

  it('rejects over-limit input locally and keeps the text without submitting', async () => {
    const c = context();
    renderSection(c);
    const prompt = await screen.findByLabelText(/音色描述/);
    fireEvent.change(prompt, { target: { value: '字'.repeat(2001) } });
    expect(screen.getByText('2001')).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText(/试听文本/), { target: { value: '试听' } });
    fireEvent.click(screen.getByRole('button', { name: '提交设计' }));
    expect(await screen.findByText(/不能超过 2000 个字符/)).toBeInTheDocument();
    expect((c.api.request as any).mock.calls.some((call: any[]) => call[1] === 'POST' && String(call[0]).startsWith('speech/designs?'))).toBe(false);
    expect((prompt as HTMLTextAreaElement).value).toContain('字'.repeat(2001));
  });

  it('submits with a fresh operation id, displays the selected candidate and only sends selection on select', async () => {
    const c = context();
    renderSection(c);
    const prompt = await screen.findByLabelText(/音色描述/);
    fireEvent.change(prompt, { target: { value: '低沉温柔的成年男声' } });
    fireEvent.change(screen.getByLabelText(/试听文本/), { target: { value: '这是一段试听文本' } });
    fireEvent.click(screen.getByRole('button', { name: '提交设计' }));
    await waitFor(() => {
      const post = (c.api.request as any).mock.calls.find((call: any[]) => call[1] === 'POST' && String(call[0]).startsWith('speech/designs?'));
      expect(post).toBeTruthy();
      expect(post[0]).toContain('tenant=t1');
      expect(post[2]).toMatchObject({ alias: 'voice-a', prompt: '低沉温柔的成年男声', preview_text: '这是一段试听文本' });
      expect(post[3]).toEqual(expect.any(String));
    });
    const before = (c.api.request as any).mock.calls.length;
    fireEvent.click(await screen.findByRole('button', { name: '选定' }));
    await waitFor(() => {
      const calls = (c.api.request as any).mock.calls.slice(before);
      expect(calls.some((call: any[]) => String(call[0]).includes('/selection'))).toBe(true);
    });
  });

  it('renders a failed design-record read instead of silently showing an empty table', async () => {
    const c = context();
    (c.api.request as any).mockImplementation(async (path: string) => {
      if (path.startsWith('speech/designs/available')) return { can_design: true, reason: '', voices: [], selection: {} };
      if (path.startsWith('speech/designs?')) throw new ConsoleError('invalid_request', 400);
      return {};
    });
    renderSection(c);
    const error = await screen.findByText('请求格式或参数无效');
    expect(error).toHaveAttribute('data-speech-design-list-error');
  });

  it('rejects a display name with a control character or over the limit without submitting', async () => {
    const c = context();
    renderSection(c);
    await screen.findByLabelText(/音色描述/);
    fireEvent.change(screen.getByLabelText(/音色描述/), { target: { value: '低沉温柔的成年男声' } });
    fireEvent.change(screen.getByLabelText(/试听文本/), { target: { value: '这是一段试听文本' } });
    for (const value of ['bad\u0001name', '\u007f', '名'.repeat(65)]) {
      fireEvent.change(screen.getByLabelText(/显示名/), { target: { value } });
      fireEvent.click(screen.getByRole('button', { name: '提交设计' }));
      expect(await screen.findByText(/显示名需为 1–64 个字符且不含控制字符/)).toBeInTheDocument();
    }
    expect((c.api.request as any).mock.calls.some((call: any[]) => call[1] === 'POST' && String(call[0]).startsWith('speech/designs?'))).toBe(false);
  });

  it('plays the trial through the product audio endpoint and never exposes the hex payload', async () => {
    const c = context();
    renderSection(c);
    fireEvent.click((await screen.findAllByRole('button', { name: '试听' }))[0]);
    expect((c.api.url as any).mock.calls.some((call: any[]) => String(call[0]).includes('speech/designs/design-req-1/trial'))).toBe(true);
  });

  it('renders the three fee states without disguising partial knowledge', async () => {
    const cases = [
      { record: { ...designRecord, fee_micro_usd: null, fee_source: 'unknown', usage_characters: null, preview_fee_status: 'unknown', preview_fee_micro_usd: null, voice_fee_micro_usd: null }, text: '未知 / 待确认' },
      { record: { ...designRecord, fee_micro_usd: '7', fee_source: 'configured_voice_price', usage_characters: null, preview_fee_status: 'unknown', preview_fee_micro_usd: null, voice_fee_micro_usd: 7 }, text: '0.000007 USD' },
      { record: { ...designRecord, fee_micro_usd: '5', fee_source: 'provider_receipt' }, text: '0.000005 USD' },
    ];
    for (const test of cases) {
      const c = context();
      (c.api.request as any).mockImplementation(async (path: string) => {
        if (path.startsWith('speech/designs/available')) return { can_design: true, reason: '', voices: [{ ...designVoice, fee_micro_usd: test.record.fee_micro_usd, fee_source: test.record.fee_source }], selection: {} };
        if (path.startsWith('speech/designs?')) return { data: [test.record], next_cursor: null };
        return {};
      });
      const view = renderSection(c);
      expect((await screen.findAllByText(test.text)).length).toBeGreaterThan(0);
      view.unmount();
    }
  });
});

describe('speech design state isolation', () => {
  function multiKeyContext() {
    const c: any = context({
      collection: vi.fn(async (path: string) =>
        path.includes('keys')
          ? [
              { id: 'key-1', name: 'Key One', hint: 'k1', usable: true, speech_models: ['voice-a'] },
              { id: 'key-2', name: 'Key Two', hint: 'k2', usable: true, speech_models: ['voice-a'] },
            ]
          : [{ alias: 'voice-a', enabled: true, kind: 'speech', tenant_character_rate: 1000000, speech_design_enabled: true }],
      ),
    });
    (c.api.request as any).mockImplementation(async (path: string, method: string = 'GET') => {
      if (path.startsWith('speech/designs/available')) {
        const key = new URLSearchParams(path.split('?')[1] ?? '').get('key');
        if (key === 'key-2') return { can_design: true, reason: '', voices: [], selection: {} };
        return {
          can_design: true,
          reason: '',
          voices: [{ ...designVoice, selected: false }],
          selection: { request_id: 'design-req-1', voice_id: 'design-voice-1', display_name: '我的设计音色', state: 'ready', valid: true, reason: null },
        };
      }
      if (path.startsWith('speech/designs?')) return { data: [designRecord], next_cursor: null };
      if (path.includes('/selection') && method === 'POST') return { ...designVoice, selected: true };
      if (path.startsWith('speech/voices')) return { alias: 'voice-a', voices: [{ voice_id: 'male-qn-qingse', voice_name: '系统音色' }], fetched_at: '2026-12-04T12:00:00Z', cached: false };
      if (path.startsWith('speech/clones')) return { voices: [], data: [], next_cursor: null };
      return {};
    });
    return c;
  }

  it('clears the form, candidates, selection and trial when the Key changes', async () => {
    const c = multiKeyContext();
    render(
      <ConsoleContext.Provider value={c}>
        <SpeechPage />
      </ConsoleContext.Provider>,
    );
    await screen.findByLabelText(/音色描述/);
    fireEvent.change(screen.getByLabelText(/音色描述/), { target: { value: '切换 Key 前的描述' } });
    fireEvent.change(screen.getByLabelText(/试听文本/), { target: { value: '切换 Key 前的试听' } });
    fireEvent.change(screen.getByLabelText(/显示名/), { target: { value: '切换前显示名' } });
    await screen.findByText('我的设计音色');
    fireEvent.click(await screen.findByRole('button', { name: '选定' }));
    fireEvent.click(screen.getByLabelText(/我的设计音色/));
    await waitFor(() => expect(document.querySelector('[data-speech-design-voice-select]')?.getAttribute('data-speech-design-selected')).toBe('1'));
    const demoButton = document.querySelector('[data-speech-design-available-item] button[data-speech-design-demo-audio]')!;
    fireEvent.click(demoButton);
    await waitFor(() => expect(document.querySelector('[data-speech-design-demo-player]')).not.toBeNull());

    fireEvent.change(screen.getByLabelText('本次使用的 Key'), { target: { value: 'key-2' } });
    await waitFor(() => expect((screen.getByLabelText('本次使用的 Key') as HTMLSelectElement).value).toBe('key-2'));
    await waitFor(() => expect((screen.getByLabelText(/音色描述/) as HTMLTextAreaElement).value).toBe(''));
    expect((screen.getByLabelText(/试听文本/) as HTMLTextAreaElement).value).toBe('');
    expect((screen.getByLabelText(/显示名/) as HTMLInputElement).value).toBe('');
    await waitFor(() => expect(document.querySelectorAll('[data-speech-design-available-item]').length).toBe(0));
    expect(document.querySelector('[data-speech-design-demo-player]')).toBeNull();
    await waitFor(() => expect(document.querySelector('[data-speech-design-voice-select]')?.getAttribute('data-speech-design-selected')).toBe('0'));
  });

  it('clears the form when the model or tenant changes', async () => {
    let tenant = 't1';
    const c: any = context({
      tenant: 't1',
      collection: vi.fn(async (path: string) =>
        path.includes('keys')
          ? [{ id: 'key-1', name: 'Key One', hint: 'k1', usable: true, speech_models: ['voice-a', 'voice-b'] }]
          : [
              { alias: 'voice-a', enabled: true, kind: 'speech', tenant_character_rate: 1000000, speech_design_enabled: true },
              { alias: 'voice-b', enabled: true, kind: 'speech', tenant_character_rate: 1000000, speech_design_enabled: true },
            ],
      ),
      scoped: vi.fn((path: string) => `${path}${path.includes('?') ? '&' : '?'}tenant=${tenant}`),
    });
    (c.api.request as any).mockImplementation(async (path: string) => {
      if (path.startsWith('speech/designs/available')) return { can_design: true, reason: '', voices: [], selection: {} };
      if (path.startsWith('speech/designs?')) return { data: [], next_cursor: null };
      if (path.startsWith('speech/voices')) return { alias: 'voice-a', voices: [], fetched_at: '2026-12-04T12:00:00Z', cached: false };
      if (path.startsWith('speech/clones')) return { voices: [], data: [], next_cursor: null };
      return {};
    });
    const view = render(
      <ConsoleContext.Provider value={c}>
        <SpeechPage />
      </ConsoleContext.Provider>,
    );
    fireEvent.change(await screen.findByLabelText(/音色描述/), { target: { value: '模型切换前的描述' } });
    fireEvent.change(screen.getByLabelText('语音模型'), { target: { value: 'voice-b' } });
    await waitFor(() => expect((screen.getByLabelText('语音模型') as HTMLSelectElement).value).toBe('voice-b'));
    await waitFor(() => expect((screen.getByLabelText(/音色描述/) as HTMLTextAreaElement).value).toBe(''));

    fireEvent.change(screen.getByLabelText(/音色描述/), { target: { value: '租户切换前的描述' } });
    tenant = 't2';
    view.rerender(
      <ConsoleContext.Provider value={{ ...c, tenant: 't2' }}>
        <SpeechPage />
      </ConsoleContext.Provider>,
    );
    await waitFor(() => expect((screen.getByLabelText(/音色描述/) as HTMLTextAreaElement).value).toBe(''));
  });

  it('discards a late candidate response after the refresh token changes', async () => {
    const c = context();
    const pending: Array<(value: any) => void> = [];
    let availableCalls = 0;
    (c.api.request as any).mockImplementation(async (path: string) => {
      if (path.startsWith('speech/designs/available')) {
        availableCalls += 1;
        if (availableCalls === 1) return new Promise(resolve => pending.push(resolve));
        return { can_design: true, reason: '', voices: [{ ...designVoice, request_id: 'fresh-req', display_name: '刷新后的候选' }], selection: {} };
      }
      if (path.startsWith('speech/designs?')) return { data: [], next_cursor: null };
      return {};
    });
    const section = (refreshToken: number) => (
      <ConsoleContext.Provider value={c}>
        <SpeechDesignSection tenant="t1" alias="voice-a" keyID="key-1" models={[{ alias: 'voice-a', speech_design_enabled: true }]} keys={[{ id: 'key-1', usable: true, speech_models: ['voice-a'] }]} refreshToken={refreshToken} />
      </ConsoleContext.Provider>
    );
    const view = render(section(0));
    await waitFor(() => expect(pending.length).toBe(1));
    view.rerender(section(1));
    expect(await screen.findByText('刷新后的候选')).toBeInTheDocument();
    await act(async () => {
      pending[0]({ can_design: true, reason: '', voices: [{ ...designVoice, request_id: 'stale-req', display_name: '迟到的候选' }], selection: {} });
    });
    await waitFor(() => expect(screen.queryByText('迟到的候选')).not.toBeInTheDocument());
    expect(screen.getByText('刷新后的候选')).toBeInTheDocument();
  });
});

describe('speech page designed source', () => {
  it('uses the explicitly selected design voice with a synchronous generation', async () => {
    const c = context();
    render(
      <ConsoleContext.Provider value={c}>
        <SpeechPage />
      </ConsoleContext.Provider>,
    );
    await screen.findByText(/我的设计音色/);
    const radio = await screen.findByLabelText(/我的设计音色/);
    fireEvent.click(radio);
    await waitFor(() => {
      expect(screen.getAllByText(/design-voice-1/).length).toBeGreaterThan(0);
    });
    fireEvent.change(screen.getByLabelText('文本'), { target: { value: '用设计音色朗读另一段文字' } });
    fireEvent.click(screen.getByRole('button', { name: '生成并朗读' }));
    await waitFor(() => {
      const post = (c.api.request as any).mock.calls.find((call: any[]) => call[1] === 'POST' && String(call[0]).startsWith('speech/syntheses'));
      expect(post).toBeTruthy();
      expect(post[2]).toMatchObject({ alias: 'voice-a', voice_id: 'design-voice-1', stream: false });
    });
  });
});
