import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { PlaygroundPage } from '../src/features/playground';
import { ConsoleContext, type ConsoleContextValue } from '../src/shared/context';

// 离线复现多轮流式 Playground 的页面行为：目录过滤、上下文组装、本地校验、
// SSE 增量渲染、错误呈现与恢复。HTTP 全部替换，状态必须留在页面组件内。

const catalog = [
  { alias: 'chat-a', enabled: true, kind: 'chat' },
  { alias: 'embed-b', enabled: true, kind: 'embeddings' },
  { alias: 'off-c', enabled: false, kind: 'chat' },
];

function consoleStub({ handoff = null, list = catalog }: { handoff?: { key?: string; model?: string } | null; list?: any[] } = {}) {
  const storageWrites: string[] = [];
  const value = {
    consumeHandoff: vi.fn(() => handoff),
    collection: vi.fn(async () => list),
    scoped: (path: string) => `tenant-scope/${path}`,
    api: { track: vi.fn(), untrack: vi.fn(), request: vi.fn() },
    notice: vi.fn(),
    user: { id: 'user-1', account: 'admin', platform: true },
    tenant: '',
  } as unknown as ConsoleContextValue;
  return { value, storageWrites };
}

type Handler = (init: RequestInit | undefined) => Response | Promise<Response>;

function stubFetch(handlers: Handler[]) {
  const fetchMock = vi.fn(async (_input: any, init: any) => {
    const handler = handlers.shift();
    if (!handler) throw new Error('unexpected gateway call');
    return handler(init);
  });
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

const encoder = new TextEncoder();

function jsonBody(init: RequestInit | undefined): any {
  return JSON.parse(String(init?.body ?? '{}'));
}

function abortableSse(chunks: string[], requestId = 'req-1') {
  // 闸门是预创建的 Promise：无论 open() 在流读取前还是读取后调用，后续
  // 字块都等同一个闸门；abort 时挂起读取立即以 AbortError 拒绝。
  const holds = chunks.slice(1).map(() => {
    let release!: () => void;
    const promise = new Promise<void>(resolve => { release = resolve; });
    return { promise, release };
  });
  let index = 0;
  let signal: AbortSignal | null = null;
  let streamController: ReadableStreamDefaultController<Uint8Array> | null = null;
  const abortError = () => new DOMException('The operation was aborted.', 'AbortError');
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      streamController = controller;
    },
    async pull(controller) {
      if (index >= chunks.length) {
        controller.close();
        return;
      }
      const hold = index > 0 ? holds[index - 1] : null;
      if (hold) {
        await Promise.race([
          hold.promise,
          new Promise<void>((_, reject) => {
            signal?.addEventListener('abort', () => reject(abortError()), { once: true });
          }),
        ]);
      }
      controller.enqueue(encoder.encode(chunks[index++]));
    },
  });
  const response = new Response(stream, { status: 200, headers: { 'Content-Type': 'text/event-stream', 'X-Request-ID': requestId } });
  const handler: Handler = init => {
    signal = init?.signal ?? null;
    signal?.addEventListener('abort', () => {
      try {
        streamController?.error(abortError());
      } catch {
        // already errored or closed
      }
    }, { once: true });
    return response;
  };
  return { handler, open: (count = 1) => { for (let step = 0; step < count; step++) holds[step]?.release(); } };
}

const sseFrame = (payload: string) => `data: ${payload}\n\n`;
const deltaFrame = (text: string) => sseFrame(JSON.stringify({ choices: [{ index: 0, delta: { content: text } }] }));
const usageFrame = () => sseFrame(JSON.stringify({ choices: [], usage: { prompt_tokens: 3, completion_tokens: 4, total_tokens: 7 } }));

async function readyPlayground(stub = consoleStub()) {
  render(
    <ConsoleContext.Provider value={stub.value}>
      <PlaygroundPage />
    </ConsoleContext.Provider>,
  );
  await waitFor(() => expect(stub.value.collection).toHaveBeenCalled());
  return stub;
}

async function fillBasics() {
  fireEvent.change(screen.getByLabelText('应用API Key（不会保存）'), { target: { value: 'sk-session-key' } });
  // 目录读取是异步的：等选项就绪再选择，避免受控 select 丢掉变更。
  await waitFor(() => expect(screen.getByLabelText('公共模型名').textContent).toContain('chat-a'));
  fireEvent.change(screen.getByLabelText('公共模型名'), { target: { value: 'chat-a' } });
  fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: 'turn one' } });
}

beforeEach(() => {
  window.history.replaceState(null, '', '/admin');
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('Playground 模型目录', () => {
  it('只提供目录中启用的 chat 模型', async () => {
    await readyPlayground();
    await waitFor(() => expect(screen.getByLabelText('公共模型名').textContent).toContain('请选择模型'));
    const options = [...screen.getByLabelText('公共模型名').querySelectorAll('option')].map(option => option.value);
    expect(options).toContain('chat-a');
    expect(options).not.toContain('embed-b');
    expect(options).not.toContain('off-c');
  });

  it('交接别名不在 chat 过滤列表时置空并提示，不静默替换', async () => {
    await readyPlayground(consoleStub({ handoff: { key: 'sk-handoff', model: 'embed-b' } }));
    expect((screen.getByLabelText('应用API Key（不会保存）') as HTMLInputElement).value).toBe('sk-handoff');
    await screen.findByText('当前目录无此 chat 模型：embed-b');
    expect((screen.getByLabelText('公共模型名') as HTMLSelectElement).value).toBe('');
  });

  it('目录读取失败显示错误与重试，不降级为自由文本', async () => {
    const failing = consoleStub();
    failing.value.collection = vi.fn().mockRejectedValueOnce(new Error('存储暂时不可用')).mockResolvedValue(catalog);
    render(
      <ConsoleContext.Provider value={failing.value}>
        <PlaygroundPage />
      </ConsoleContext.Provider>,
    );
    await screen.findByText(/读取模型目录失败：存储暂时不可用/);
    fireEvent.click(screen.getByRole('button', { name: '重新读取目录' }));
    await waitFor(() => expect(screen.getByLabelText('公共模型名').textContent).toContain('chat-a'));
  });
});

describe('Playground 多轮上下文与参数', () => {
  it('组装系统提示词、完成轮与新用户消息，仅携带已填参数', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    fireEvent.change(screen.getByLabelText('系统提示词（可留空）'), { target: { value: 'be brief' } });
    fireEvent.change(screen.getByLabelText('温度（0–2，可留空）'), { target: { value: '1.5' } });
    fireEvent.click(screen.getByLabelText('SSE流式', { exact: true }));
    const { handler, open } = abortableSse([deltaFrame('hello'), usageFrame() + deltaFrame(' world') + sseFrame('[DONE]')]);
    handlers.push(handler);
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('hello');
    // 首个增量已渲染而流仍未结束：证明逐帧渲染而不是缓冲整流。
    expect(screen.queryByText(/共 7 tokens/)).toBeNull();
    open();
    await screen.findByText(/共 7 tokens/);
    await screen.findByText('hello world');
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const first = fetchMock.mock.calls[0];
    expect(first[0]).toBe('/v1/chat/completions');
    expect(first[1].headers.Authorization).toBe('Bearer sk-session-key');
    expect(first[1].headers['Idempotency-Key']).toBeTruthy();
    const firstBody = jsonBody(first[1]);
    expect(firstBody).toEqual({ model: 'chat-a', messages: [{ role: 'system', content: 'be brief' }, { role: 'user', content: 'turn one' }], stream: true, stream_options: { include_usage: true }, temperature: 1.5 });
    fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: 'turn two' } });
    // 第二轮仍处于流式模式：响应用 SSE 帧携带增量与 usage 块。
    handlers.push(() => {
      const again = deltaFrame('again');
      const tail = usageFrame() + sseFrame('[DONE]');
      return new Response(new ReadableStream<Uint8Array>({
        start(controller) {
          controller.enqueue(encoder.encode(again));
          controller.enqueue(encoder.encode(tail));
          controller.close();
        },
      }), { status: 200, headers: { 'Content-Type': 'text/event-stream', 'X-Request-ID': 'req-2' } });
    });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('again');
    const secondBody = jsonBody(fetchMock.mock.calls[1][1]);
    expect(secondBody.messages).toEqual([
      { role: 'system', content: 'be brief' },
      { role: 'user', content: 'turn one' },
      { role: 'assistant', content: 'hello world' },
      { role: 'user', content: 'turn two' },
    ]);
    expect(secondBody.max_tokens).toBeUndefined();
    expect(screen.getAllByText(/请求 req-2/).length).toBeGreaterThan(0);
  });

  it('非法温度与长度在本地拒绝，不发起网关调用', async () => {
    const fetchMock = stubFetch([]);
    await readyPlayground();
    await fillBasics();
    fireEvent.change(screen.getByLabelText('温度（0–2，可留空）'), { target: { value: '5' } });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    expect(screen.getByText('温度必须是 0–2 之间的数值')).toBeTruthy();
    expect(fetchMock).not.toHaveBeenCalled();
    fireEvent.change(screen.getByLabelText('温度（0–2，可留空）'), { target: { value: '' } });
    fireEvent.change(screen.getByLabelText('最大输出长度（正整数，可留空）'), { target: { value: '0' } });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    expect(screen.getByText('最大输出长度必须是正整数')).toBeTruthy();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('清空对话只重置轮次，保留 Key、模型与参数', async () => {
    const handlers: Handler[] = [];
    stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    handlers.push(() => new Response(JSON.stringify({ choices: [{ message: { role: 'assistant', content: 'done' } }], usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 } }), { status: 200, headers: { 'X-Request-ID': 'req-1' } }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('done');
    fireEvent.change(screen.getByLabelText('系统提示词（可留空）'), { target: { value: 'kept' } });
    fireEvent.click(screen.getByRole('button', { name: '清空对话' }));
    await waitFor(() => expect(screen.getByText('尚未调用')).toBeTruthy());
    expect((screen.getByLabelText('应用API Key（不会保存）') as HTMLInputElement).value).toBe('sk-session-key');
    expect((screen.getByLabelText('公共模型名') as HTMLSelectElement).value).toBe('chat-a');
    expect((screen.getByLabelText('系统提示词（可留空）') as HTMLTextAreaElement).value).toBe('kept');
    expect((screen.getByLabelText('消息', { exact: true }) as HTMLTextAreaElement).value).toBe('');
  });
});

describe('Playground 失败呈现与恢复', () => {
  it('无效 Key 用 Playground 本地文案，不冒充控制台会话失效', async () => {
    const handlers: Handler[] = [];
    stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    handlers.push(() => new Response(JSON.stringify({ error: { code: 'unauthorized' } }), { status: 401, headers: { 'X-Request-ID': 'req-401' } }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('调用失败：应用API Key 无效或已停用，请检查后重试');
    expect(screen.queryByText('未登录或会话已失效')).toBeNull();
    expect(screen.getByText('请就地修改 Key 后重发；已完成的对话会保留。')).toBeTruthy();
    expect(screen.getByText(/请求 req-401/)).toBeTruthy();
  });

  it('限流轮显示词典原因与纠正提示', async () => {
    const handlers: Handler[] = [];
    stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    handlers.push(() => new Response(JSON.stringify({ error: { code: 'tenant_calls_exceeded' } }), { status: 429, headers: { 'X-Request-ID': 'req-429' } }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('调用失败：本周期调用次数已用尽');
    expect(screen.getByText('请等待限额窗口后重发、调整限额或更换 Key。')).toBeTruthy();
  });

  it('流中错误帧标记失败并可重发，重发上下文不含未完成轮', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    fireEvent.click(screen.getByLabelText('SSE流式', { exact: true }));
    const { handler, open } = abortableSse([deltaFrame('par'), sseFrame(JSON.stringify({ error: { code: 'stream_interrupted' } }))]);
    handlers.push(handler);
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    open();
    await screen.findByText('调用失败：流式响应中断，费用可能待确认');
    expect(screen.getAllByText(/费用可能待确认/).length).toBeGreaterThan(0);
    handlers.push(init => {
      const body = jsonBody(init);
      expect(body.messages).toEqual([{ role: 'user', content: 'turn one' }]);
      // 重发仍处于流式模式：以完整 SSE 流返回恢复内容与 usage。
      return new Response(new ReadableStream<Uint8Array>({
        start(controller) {
          controller.enqueue(encoder.encode(deltaFrame('recovered') + usageFrame() + sseFrame('[DONE]')));
          controller.close();
        },
      }), { status: 200, headers: { 'Content-Type': 'text/event-stream', 'X-Request-ID': 'req-2' } });
    });
    fireEvent.click(screen.getByRole('button', { name: '重发最后一轮' }));
    await screen.findByText('recovered');
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it('流未收到结束标记时按中断呈现并提示费用待确认', async () => {
    const handlers: Handler[] = [];
    stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    fireEvent.click(screen.getByLabelText('SSE流式', { exact: true }));
    const { handler, open } = abortableSse([deltaFrame('half')]);
    handlers.push(handler);
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    open();
    await screen.findByText('调用失败：流式响应中断，费用可能待确认');
    expect(screen.getByText('流未收到正常结束标记，费用可能待确认')).toBeTruthy();
  });

  it('停止保留部分输出、标注费用待确认，并不进入后续上下文', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    fireEvent.click(screen.getByLabelText('SSE流式', { exact: true }));
    // 第二个字块始终被闸门挂住：只有首个增量先渲染，停止发生在流进行中。
    const { handler } = abortableSse([deltaFrame('partial'), deltaFrame(' never')]);
    handlers.push(handler);
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('partial');
    expect(screen.queryByText(/never/)).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '停止本地接收（费用可能待确认）' }));
    await screen.findByText('已停止本地接收；费用可能待确认。该轮不进入后续上下文，可重发。');
    expect(screen.getByText('partial')).toBeTruthy();
    handlers.push(init => {
      const body = jsonBody(init);
      expect(body.messages).toEqual([{ role: 'user', content: 'turn one' }]);
      return new Response(new ReadableStream<Uint8Array>({
        start(controller) {
          controller.enqueue(encoder.encode(deltaFrame('resent') + usageFrame() + sseFrame('[DONE]')));
          controller.close();
        },
      }), { status: 200, headers: { 'Content-Type': 'text/event-stream', 'X-Request-ID': 'req-3' } });
    });
    fireEvent.click(screen.getByRole('button', { name: '重发最后一轮' }));
    await screen.findByText('resent');
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it('非流式响应缺用量时如实标注未知', async () => {
    const handlers: Handler[] = [];
    stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    handlers.push(() => new Response(JSON.stringify({ choices: [{ message: { role: 'assistant', content: 'controlled unknown' } }] }), { status: 200, headers: { 'X-Request-ID': 'req-u' } }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('controlled unknown');
    expect(screen.getByText(/用量未知/)).toBeTruthy();
    expect(screen.queryByText(/共 .* tokens/)).toBeNull();
  });
});

describe('Playground 会话内 Key 生命周期', () => {
  it('不写入浏览器存储，卸载后状态清空', async () => {
    const setItemSpy = vi.spyOn(Storage.prototype, 'setItem').mockName('setItem');
    const getItemSpy = vi.spyOn(Storage.prototype, 'getItem').mockName('getItem');
    const handlers: Handler[] = [];
    stubFetch(handlers);
    const stub = consoleStub({ handoff: { key: 'sk-once' } });
    const view = render(
      <ConsoleContext.Provider value={stub.value}>
        <PlaygroundPage />
      </ConsoleContext.Provider>,
    );
    expect((screen.getByLabelText('应用API Key（不会保存）') as HTMLInputElement).value).toBe('sk-once');
    await fillBasics();
    handlers.push(() => new Response(JSON.stringify({ choices: [{ message: { role: 'assistant', content: 'done' } }] }), { status: 200, headers: { 'X-Request-ID': 'req-1' } }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('done');
    expect(setItemSpy).not.toHaveBeenCalled();
    expect(getItemSpy).not.toHaveBeenCalled();
    // 卸载并重新挂载：状态属于页面组件，刷新/切页后不允许从任何存储恢复。
    view.unmount();
    const fresh = consoleStub();
    render(
      <ConsoleContext.Provider value={fresh.value}>
        <PlaygroundPage />
      </ConsoleContext.Provider>,
    );
    expect((screen.getByLabelText('应用API Key（不会保存）') as HTMLInputElement).value).toBe('');
    expect(screen.getByText('尚未调用')).toBeTruthy();
    expect((fresh.value.consumeHandoff as ReturnType<typeof vi.fn>).mock.calls.length).toBe(1);
  });
});
