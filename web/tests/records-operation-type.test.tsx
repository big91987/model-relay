import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderApp } from './app-harness';

// User-facing reproduction of issue #191: the call log must show the durable
// operation type for each request. A plain chat (Token) request is not a
// speech operation, and its detail must not expose speech-only facts.

const tenant = { id: 'tenant-alpha', name: 'Journey Alpha', active: true, role: 'administrator' };
const key = {
  id: 'key-primary',
  name: 'Primary journey key',
  application: 'journey',
  hint: 'sk-…abcd',
  models: ['journey-one'],
  enabled: true,
  expires_at: null,
  revision: 3,
  diagnostic_members: [],
};

function row(overrides: Record<string, any>): Record<string, any> {
  return {
    time: '2026-11-01T12:00:00Z',
    alias: 'journey-one',
    key_id: key.id,
    tenant_id: tenant.id,
    state: 'success',
    total_tokens: 7,
    confirmed_input_tokens: '3',
    confirmed_output_tokens: '4',
    fee_micro_usd: '14',
    cost_micro_usd: '4',
    duration_ms: 12,
    pending: 0,
    ...overrides,
  };
}

const chatRow = row({ id: 'req-chat', operation_type: 'token_request', usage_unit: 'tokens', prompt_tokens: 3, completion_tokens: 4 });
const speechRow = row({
  id: 'req-speech',
  operation_type: 'speech_synthesis',
  usage_unit: 'characters',
  total_tokens: null,
  confirmed_input_tokens: null,
  confirmed_output_tokens: null,
  usage_characters: 5,
  confirmed_characters: 5,
  voice_id: 'male-qn-qingse',
  audio_state: 'ready',
});
const unknownRow = row({ id: 'req-unknown', operation_type: undefined, usage_unit: 'tokens' });
const unrecognisedRow = row({ id: 'req-unrecognised', operation_type: 'future_operation', usage_unit: 'tokens' });

const details: Record<string, any> = {
  'req-chat': row({ id: 'req-chat', operation_type: 'token_request', usage_unit: 'tokens', charge_entries: [] }),
  'req-speech': row({
    id: 'req-speech',
    operation_type: 'speech_synthesis',
    usage_unit: 'characters',
    total_tokens: null,
    prompt_tokens: null,
    completion_tokens: null,
    usage_characters: 5,
    confirmed_characters: 5,
    voice_id: 'male-qn-qingse',
    voice_name: '青涩青年音色',
    audio_state: 'none',
    speech_params: '{}',
    charge_entries: [],
  }),
};

function json(value: unknown): Response {
  return new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } });
}

function handle(url: URL): Response {
  const path = url.pathname;
  if (path === '/healthz') return json({ version: 'test', storage_schema: 3 });
  if (path === '/admin/api/session') {
    return json({ user: { id: 'user-owner', account: 'owner@example.test', platform: false }, csrf: 'csrf', expires_at: '2099-01-01T00:00:00Z' });
  }
  if (path === '/admin/api/tenants') return json([tenant]);
  if (path === `/admin/api/tenants/${tenant.id}/keys`) return json([key]);
  if (path === '/admin/api/workspace/requests') {
    return json({ page: 1, page_size: 25, total: 4, items: [chatRow, speechRow, unknownRow, unrecognisedRow] });
  }
  if (path.startsWith('/admin/api/workspace/requests/')) {
    const id = decodeURIComponent(path.slice('/admin/api/workspace/requests/'.length));
    return details[id] ? json(details[id]) : json({ error: { code: 'not_found' } });
  }
  return json({ error: { code: 'not_found' } });
}

beforeEach(() => {
  vi.stubGlobal('fetch', vi.fn(async (input: any) => {
    const raw = typeof input === 'string' ? input : String(input.url ?? input);
    return handle(new URL(raw, 'http://localhost'));
  }));
  window.history.replaceState(null, '', '/admin');
  window.location.hash = '';
});

afterEach(() => {
  vi.unstubAllGlobals();
});

async function openRecords() {
  renderApp();
  await screen.findByRole('button', { name: '调用日志' });
  fireEvent.click(screen.getByRole('button', { name: '调用日志' }));
  await waitFor(() => expect(document.getElementById('page-title')?.textContent).toBe('调用日志'));
  await screen.findByLabelText('Request ID');
}

describe('records operation type', () => {
  it('shows the readable operation type for chat and speech rows', async () => {
    await openRecords();
    expect(await screen.findByRole('columnheader', { name: '操作类型' })).toBeInTheDocument();
    const chat = screen.getByText(chatRow.id).closest('tr')!;
    const speech = screen.getByText(speechRow.id).closest('tr')!;
    expect(chat).toHaveTextContent('Token 请求');
    expect(speech).toHaveTextContent('语音合成');
    expect(screen.getByText(unknownRow.id).closest('tr')!).toHaveTextContent('未知');
    expect(screen.getByText(unrecognisedRow.id).closest('tr')!).toHaveTextContent('未知（future_operation）');
  });

  it('renders the chat detail as a Token request with no speech facts', async () => {
    await openRecords();
    fireEvent.click(within(screen.getByText(chatRow.id).closest('tr')!).getByRole('button', { name: '详情 / 核对' }));
    await screen.findByText('请求详情 · req-chat');
    const content = document.getElementById('detail-content')!;
    expect(content).toHaveTextContent('操作类型');
    expect(content).toHaveTextContent('Token 请求');
    expect(content).not.toHaveTextContent('voice_id');
    expect(content).not.toHaveTextContent('voice_source');
    expect(content).not.toHaveTextContent('audio_state');
    expect(content).not.toHaveTextContent('speech_params');
  });
});
