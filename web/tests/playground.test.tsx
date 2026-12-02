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

// jsdom 没有 URL.createObjectURL：用可检查的桩替换 Blob→URL 链路，只断言
// 浏览器真实可见的部分（Blob 文本、下载文件名、anchor 点击）。
let restoreDownload: (() => void) | null = null;

function stubDownload() {
  const blobs: Blob[] = [];
  const downloads: { download: string; href: string }[] = [];
  const createDescriptor = Object.getOwnPropertyDescriptor(URL, 'createObjectURL');
  const revokeDescriptor = Object.getOwnPropertyDescriptor(URL, 'revokeObjectURL');
  const createObjectURL = vi.fn((blob: Blob) => {
    blobs.push(blob);
    return `blob:playground-${blobs.length}`;
  });
  Object.defineProperty(URL, 'createObjectURL', { configurable: true, writable: true, value: createObjectURL });
  Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, writable: true, value: vi.fn() });
  const anchorClick = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
    downloads.push({ download: this.download, href: this.href });
  });
  restoreDownload = () => {
    anchorClick.mockRestore();
    // 延迟 revoke 的回调可能在用例结束后触发，因此恢复时保留安全的空实现。
    Object.defineProperty(URL, 'createObjectURL', createDescriptor ?? { configurable: true, writable: true, value: undefined });
    Object.defineProperty(URL, 'revokeObjectURL', revokeDescriptor ?? { configurable: true, writable: true, value: () => {} });
    restoreDownload = null;
  };
  return { blobs, downloads, createObjectURL, anchorClick };
}

// 始终停在首帧之前的流：只用于断言 pending 轮不编造占位正文。
function heldSse(requestId = 'req-held') {
  let controller: ReadableStreamDefaultController<Uint8Array> | null = null;
  const stream = new ReadableStream<Uint8Array>({
    start(inner) {
      controller = inner;
    },
  });
  const handler: Handler = init => {
    init?.signal?.addEventListener('abort', () => {
      try {
        controller?.error(new DOMException('The operation was aborted.', 'AbortError'));
      } catch {
        // already errored or closed
      }
    }, { once: true });
    return new Response(stream, { status: 200, headers: { 'Content-Type': 'text/event-stream', 'X-Request-ID': requestId } });
  };
  return { handler };
}

async function sendNonStreaming(handlers: Handler[], user: string, reply: string, requestId = 'req-x') {
  handlers.push(() => new Response(JSON.stringify({ choices: [{ message: { role: 'assistant', content: reply } }] }), { status: 200, headers: { 'X-Request-ID': requestId } }));
  fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: user } });
  fireEvent.click(screen.getByRole('button', { name: '发送' }));
  // 多行正文不适合按文本查询；等最后一轮进入完成状态即证明响应已渲染。
  await waitFor(() => {
    const rendered = document.querySelectorAll('#call-output .round');
    expect(rendered[rendered.length - 1]?.getAttribute('data-status')).toBe('complete');
  });
}

beforeEach(() => {
  window.history.replaceState(null, '', '/admin');
});

afterEach(() => {
  restoreDownload?.();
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

describe('Playground 导出 Markdown', () => {
  it('按页面可见顺序导出完成轮，角色、轮次与文件名稳定', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    const download = stubDownload();
    await fillBasics();
    await sendNonStreaming(handlers, '第一轮问题', '第一轮答复', 'req-1');
    await sendNonStreaming(handlers, 'second turn', 'second reply', 'req-2');
    await sendNonStreaming(handlers, '第三轮', 'third reply', 'req-3');
    expect(fetchMock).toHaveBeenCalledTimes(3);

    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    await waitFor(() => expect(download.blobs.length).toBe(1));
    const text = await download.blobs[0].text();
    expect(text).toBe(
      '# Playground 对话\n' +
      '\n## 第 1 轮\n\n**用户**\n\n第一轮问题\n\n**模型**\n\n第一轮答复\n' +
      '\n## 第 2 轮\n\n**用户**\n\nsecond turn\n\n**模型**\n\nsecond reply\n' +
      '\n## 第 3 轮\n\n**用户**\n\n第三轮\n\n**模型**\n\nthird reply\n',
    );
    expect(download.downloads).toHaveLength(1);
    expect(download.downloads[0].download).toMatch(/^playground-\d{8}-\d{6}\.md$/);
    expect(download.downloads[0].href).toBe('blob:playground-1');
    expect(download.anchorClick).toHaveBeenCalledTimes(1);
    expect(fetchMock).toHaveBeenCalledTimes(3);

    // 同一会话重复导出：内容相同，且不发起任何网关调用。
    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    await waitFor(() => expect(download.blobs.length).toBe(2));
    expect(await download.blobs[1].text()).toBe(text);
    expect(fetchMock).toHaveBeenCalledTimes(3);
  });

  it('中文、emoji、代码块与原有 Markdown 内容逐字保留', async () => {
    const handlers: Handler[] = [];
    stubFetch(handlers);
    await readyPlayground();
    const download = stubDownload();
    await fillBasics();
    const user = '含 `反引号` 与 **加粗** 和 <tag> 的问题 😀\n\n第二段 & 符号';
    const reply = '中文与 emoji 😀\n\n```ts\nconst value = `<tag>`;\nif (a && b) {\n  return "&";\n}\n```\n\n行内 `code` 与 <b>标签</b> 和 & 符号\n\n';
    await sendNonStreaming(handlers, user, reply, 'req-unicode');

    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    await waitFor(() => expect(download.blobs.length).toBe(1));
    const text = await download.blobs[0].text();
    expect(text).toContain(`**用户**\n\n${user}\n`);
    expect(text).toContain(`**模型**\n\n${reply}\n`);
    // 零转义、零压缩：标签、&、反引号与尾部空行保持原样。
    expect(text).toContain('<tag>');
    expect(text).toContain('<b>标签</b>');
    expect(text).toContain('& 符号');
    expect(text).toContain('```ts\nconst value = `<tag>`;');
    expect(text).not.toContain('&lt;');
    expect(text).not.toContain('&amp;');
    expect(text).not.toContain('&quot;');
    expect(text.endsWith('& 符号\n\n\n')).toBe(true);
  });

  it('流式进行中导出已到片段并标注生成中，之后导出得到完成正文且旧快照不变', async () => {
    const handlers: Handler[] = [];
    stubFetch(handlers);
    await readyPlayground();
    const download = stubDownload();
    await fillBasics();
    fireEvent.click(screen.getByLabelText('SSE流式', { exact: true }));
    const { handler, open } = abortableSse([deltaFrame('partial'), deltaFrame(' tail') + sseFrame('[DONE]')]);
    handlers.push(handler);
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('partial');

    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    await waitFor(() => expect(download.blobs.length).toBe(1));
    const pendingText = await download.blobs[0].text();
    expect(pendingText).toContain('**用户**\n\nturn one');
    expect(pendingText).toContain('**模型**\n\npartial');
    expect(pendingText).toContain('> 状态：生成中');
    expect(pendingText).not.toContain('tail');
    expect(pendingText).not.toContain('正在调用');

    open();
    await screen.findByText('partial tail');
    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    await waitFor(() => expect(download.blobs.length).toBe(2));
    const doneText = await download.blobs[1].text();
    expect(doneText).toContain('**模型**\n\npartial tail');
    expect(doneText).not.toContain('状态：');
    // 先前导出的字符串/Blob 是点击时快照，后续增量不会改写。
    expect(await download.blobs[0].text()).toBe(pendingText);
  });

  it('停止的回复导出已到片段并标注已停止', async () => {
    const handlers: Handler[] = [];
    stubFetch(handlers);
    await readyPlayground();
    const download = stubDownload();
    await fillBasics();
    fireEvent.click(screen.getByLabelText('SSE流式', { exact: true }));
    const { handler } = abortableSse([deltaFrame('partial'), deltaFrame(' never')]);
    handlers.push(handler);
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('partial');
    fireEvent.click(screen.getByRole('button', { name: '停止本地接收（费用可能待确认）' }));
    await screen.findByText('已停止本地接收；费用可能待确认。该轮不进入后续上下文，可重发。');

    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    await waitFor(() => expect(download.blobs.length).toBe(1));
    const text = await download.blobs[0].text();
    expect(text).toContain('**模型**\n\npartial');
    expect(text).toContain('> 状态：已停止（费用可能待确认）');
    expect(text).not.toContain('生成中');
    expect(text).not.toContain('never');
    expect(text).not.toContain('（无文本输出）');
  });

  it('失败的回复导出已到片段并标注页面失败原因', async () => {
    const handlers: Handler[] = [];
    stubFetch(handlers);
    await readyPlayground();
    const download = stubDownload();
    await fillBasics();
    fireEvent.click(screen.getByLabelText('SSE流式', { exact: true }));
    const { handler, open } = abortableSse([deltaFrame('par'), sseFrame(JSON.stringify({ error: { code: 'upstream_protocol_error' } }))]);
    handlers.push(handler);
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    open();
    await screen.findByText('调用失败：上游响应不符合协议');

    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    await waitFor(() => expect(download.blobs.length).toBe(1));
    const text = await download.blobs[0].text();
    expect(text).toContain('**模型**\n\npar');
    expect(text).toContain('> 状态：失败（上游响应不符合协议；费用可能待确认）');
    expect(text).not.toContain('生成中');
    expect(text).not.toContain('req-1');
  });

  it('待首帧的生成中轮不写出调用占位或伪造正文', async () => {
    const handlers: Handler[] = [];
    stubFetch(handlers);
    await readyPlayground();
    const download = stubDownload();
    await fillBasics();
    fireEvent.click(screen.getByLabelText('SSE流式', { exact: true }));
    const { handler } = heldSse();
    handlers.push(handler);
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('正在调用…');

    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    await waitFor(() => expect(download.blobs.length).toBe(1));
    const text = await download.blobs[0].text();
    expect(text).toContain('**模型**\n\n> 状态：生成中\n');
    expect(text).not.toContain('正在调用');
    expect(text).not.toContain('（无文本输出）');

    // 收尾：停止挂起的流，避免用例结束后仍留未决读取。
    fireEvent.click(screen.getByRole('button', { name: '停止本地接收（费用可能待确认）' }));
    await screen.findByText('已停止本地接收；费用可能待确认。该轮不进入后续上下文，可重发。');
  });

  it('只导出可见对话，Key、系统提示词、模型、请求 ID 与用量不进入文件', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    const stub = await readyPlayground();
    const setItemSpy = vi.spyOn(Storage.prototype, 'setItem').mockName('setItem');
    const download = stubDownload();
    await fillBasics();
    fireEvent.change(screen.getByLabelText('系统提示词（可留空）'), { target: { value: 'hidden system prompt' } });
    fireEvent.change(screen.getByLabelText('温度（0–2，可留空）'), { target: { value: '1.5' } });
    handlers.push(() => new Response(JSON.stringify({
      choices: [{ message: { role: 'assistant', content: 'visible answer' } }],
      usage: { prompt_tokens: 3, completion_tokens: 4, total_tokens: 7 },
    }), { status: 200, headers: { 'X-Request-ID': 'req-secret-id' } }));
    fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: 'visible question' } });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('visible answer');
    await screen.findByText(/共 7 tokens/);

    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    await waitFor(() => expect(download.blobs.length).toBe(1));
    const text = await download.blobs[0].text();
    expect(text).toBe('# Playground 对话\n\n## 第 1 轮\n\n**用户**\n\nvisible question\n\n**模型**\n\nvisible answer\n');
    for (const secret of ['sk-session-key', 'hidden system prompt', 'chat-a', 'req-secret-id', 'tokens', '用量', '耗时', '请求 ']) {
      expect(text).not.toContain(secret);
    }
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(setItemSpy).not.toHaveBeenCalled();
    setItemSpy.mockRestore();
  });

  it('空会话提示可理解的原因且不创建下载', async () => {
    const stub = await readyPlayground();
    const download = stubDownload();
    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    expect(stub.value.notice).toHaveBeenCalledWith('');
    expect(stub.value.notice).toHaveBeenCalledWith('当前会话没有可导出的对话');
    expect(download.createObjectURL).not.toHaveBeenCalled();
    expect(download.anchorClick).not.toHaveBeenCalled();
  });

  it('受控下载失败给出提示，保留会话并可重试、继续对话', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    const stub = await readyPlayground();
    const download = stubDownload();
    await fillBasics();
    await sendNonStreaming(handlers, 'first question', 'first answer', 'req-1');

    download.createObjectURL.mockImplementationOnce(() => {
      throw new Error('controlled download failure');
    });
    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    await waitFor(() => expect(stub.value.notice).toHaveBeenCalledWith('导出失败，请重试'));
    expect(download.blobs).toHaveLength(0);
    expect(download.anchorClick).not.toHaveBeenCalled();
    // 失败不清空会话、Key 或输入。
    expect(screen.getByText('first answer')).toBeTruthy();
    expect((screen.getByLabelText('应用API Key（不会保存）') as HTMLInputElement).value).toBe('sk-session-key');

    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    await waitFor(() => expect(download.blobs.length).toBe(1));
    expect(download.anchorClick).toHaveBeenCalledTimes(1);
    expect(await download.blobs[0].text()).toContain('first answer');

    // 失败后仍可继续会话。
    await sendNonStreaming(handlers, 'second question', 'second answer', 'req-2');
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });
});
