import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { PlaygroundPage } from '../src/features/playground';
import { ApiClient } from '../src/shared/api';
import { ConsoleContext, type ConsoleContextValue } from '../src/shared/context';

// 离线复现多轮流式 Playground 的页面行为：目录过滤、上下文组装、本地校验、
// SSE 增量渲染、错误呈现与恢复。HTTP 全部替换，状态必须留在页面组件内。

const catalog = [
  { alias: 'chat-a', enabled: true, kind: 'chat' },
  { alias: 'embed-b', enabled: true, kind: 'embeddings' },
  { alias: 'off-c', enabled: false, kind: 'chat' },
];

function consoleStub({
  handoff = null,
  list = catalog,
  role = 'administrator',
  tenant = '',
  keys = [] as any[],
  tenantCatalog = catalog,
}: {
  handoff?: { key?: string; model?: string } | null;
  list?: any[];
  role?: string;
  tenant?: string;
  keys?: any[];
  tenantCatalog?: any[];
} = {}) {
  const storageWrites: string[] = [];
  const value = {
    consumeHandoff: vi.fn(() => handoff),
    collection: vi.fn(async (path: string) => {
      if (path.endsWith('/keys')) return keys;
      if (path === 'tenant-scope/catalog') return tenantCatalog;
      return list;
    }),
    scoped: (path: string) => `tenant-scope/${path}`,
    tenantPath: (resource: string) => `tenants/${tenant}/${resource}`,
    // The real shared transport owns the fetch call, so the page assertions see
    // exactly what production sends (same-origin credentials included) and the
    // test proves features never call fetch themselves.
    api: new ApiClient({
      epoch: () => 0,
      user: () => 'user-1',
      csrf: () => 'csrf-token',
      onUnauthorized: vi.fn(),
      onForbidden: vi.fn(),
    }),
    notice: vi.fn(),
    csrf: 'csrf-token',
    user: { id: 'user-1', account: 'admin', platform: true },
    role: () => role,
    tenant,
    tenants: tenant ? [{ id: tenant, name: 'Tenant', active: true }] : [],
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
    expect(screen.getByText('请稍后自行重发、调整限额或更换 Key；本页不会自动重试。')).toBeTruthy();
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

describe('Playground 在途请求拒绝与错误体边界', () => {
  it('Key 并发拒绝显示专属原因、错误码与 Request ID，且一个动作只发一次', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    handlers.push(() => new Response(JSON.stringify({ request_id: 'req-concurrency', error: { code: 'key_concurrency_exceeded' } }), { status: 429, headers: { 'X-Request-ID': 'req-concurrency' } }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('调用失败：在途请求已达上限（该 API Key）。');
    expect(screen.getByText('错误码：key_concurrency_exceeded')).toBeTruthy();
    expect(screen.getByText('Request ID：req-concurrency')).toBeTruthy();
    expect(screen.getByText(/本次请求未触达上游，不计入 RPM、TPM 或费用/)).toBeTruthy();
    expect(screen.queryByText(/限额窗口/)).toBeNull();
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect((screen.getByRole('button', { name: '查看同Request ID日志' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('租户并发拒绝使用租户专属原因', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    handlers.push(() => new Response(JSON.stringify({ error: { code: 'tenant_concurrency_exceeded' }, request_id: 'body-req' }), { status: 429 }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    // The body request_id is the fallback only because the header is absent.
    await screen.findByText('调用失败：在途请求已达租户上限（该租户全部 Key 合计）。');
    expect(screen.getByText('Request ID：body-req')).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  const errorBodyCases: Array<[string, number, string, string]> = [
    ['非 JSON 文本', 503, 'oops', '调用失败：服务返回 HTTP 503（错误响应不是 JSON）。'],
    ['空错误响应', 502, '', '调用失败：服务返回 HTTP 502（空错误响应）。'],
    ['JSON 语法错误', 400, '{"error":', '调用失败：服务返回 HTTP 400（错误响应无法解析）。'],
    ['缺少 error.code', 500, '{"error":{}}', '调用失败：服务返回 HTTP 500（未识别的错误结构）。'],
  ];
  it.each(errorBodyCases)('%s 保留 HTTP 状态且不冒充并发拒绝', async (_label, status, body, expected) => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    handlers.push(() => new Response(body, { status, headers: { 'Content-Type': 'application/json' } }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText(expected);
    expect(screen.queryByText(/未触达上游/)).toBeNull();
    expect(screen.queryByText(/在途请求已达上限/)).toBeNull();
    expect(screen.getByText('Request ID：未知')).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('失败轮缺少 Request ID 时详情按钮不指向此前轮次', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    await sendNonStreaming(handlers, 'turn one', 'first reply', 'req-1');
    await screen.findByText('first reply');
    // The newest round has no X-Request-ID (empty error body). The detail
    // button must not silently fall back to the earlier round's req-1.
    fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: 'turn two' } });
    handlers.push(() => new Response('', { status: 502 }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('调用失败：服务返回 HTTP 502（空错误响应）。');
    expect(screen.getByText('Request ID：未知')).toBeTruthy();
    expect((screen.getByRole('button', { name: '查看同Request ID日志' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText('本轮没有可用的 Request ID，暂时无法打开同 ID 记录。')).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it('未知 429 错误码原样回显，不显示并发专属声明', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    handlers.push(() => new Response(JSON.stringify({ error: { code: 'key_mystery_limited' } }), { status: 429, headers: { 'X-Request-ID': 'req-unknown' } }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('调用失败：未知错误（key_mystery_limited）');
    expect(screen.getByText('错误码：key_mystery_limited')).toBeTruthy();
    expect(screen.queryByText(/未触达上游/)).toBeNull();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('错误体读取中途失败保留 HTTP 状态与费用待确认提示', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    handlers.push(() => {
      const stream = new ReadableStream<Uint8Array>({
        start(controller) {
          controller.error(new Error('controlled body read failure'));
        },
      });
      return new Response(stream, { status: 503, headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'req-read' } });
    });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText(/调用失败：服务返回 HTTP 503（读取错误响应失败：controlled body read failure）/);
    expect(screen.getByText('费用可能待确认')).toBeTruthy();
    expect(screen.getByText('Request ID：req-read')).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('200 已开始流式后的并发错误码按真实中断呈现，不宣称未触达上游', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    fireEvent.click(screen.getByLabelText('SSE流式', { exact: true }));
    const { handler, open } = abortableSse([deltaFrame('started'), sseFrame(JSON.stringify({ error: { code: 'key_concurrency_exceeded' } }))]);
    handlers.push(handler);
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    open();
    await screen.findByText('调用失败：在途请求已达上限');
    expect(screen.getByText('流已开始，费用可能待确认；本页不会自动重试。')).toBeTruthy();
    expect(screen.queryByText(/未触达上游/)).toBeNull();
    expect(screen.queryByText(/不计入 RPM/)).toBeNull();
    expect(screen.queryByText('错误码：key_concurrency_exceeded')).toBeNull();
    expect(screen.getByText('started')).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledTimes(1);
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
    expect(text).toContain('> 状态：失败（上游响应不符合协议；流已开始，费用可能待确认；本页不会自动重试。）');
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

describe('Playground 输入字符数', () => {
  const systemCount = () => document.getElementById('call-system-count')?.textContent ?? null;
  const messageCount = () => document.getElementById('call-message-count')?.textContent ?? null;

  it('初始为 0，输入、粘贴、删除、清空各自更新且两区互不影响', async () => {
    const fetchMock = stubFetch([]);
    await readyPlayground();
    expect(systemCount()).toBe('系统提示词字符数：0');
    expect(messageCount()).toBe('消息字符数：0');
    const systemInput = screen.getByLabelText('系统提示词（可留空）') as HTMLTextAreaElement;
    const messageInput = screen.getByLabelText('消息', { exact: true }) as HTMLTextAreaElement;
    expect(systemInput.getAttribute('aria-describedby')).toBe('call-system-count');
    expect(messageInput.getAttribute('aria-describedby')).toBe('call-message-count');
    expect(systemInput.hasAttribute('maxlength')).toBe(false);
    expect(messageInput.hasAttribute('maxlength')).toBe(false);

    // 输入：系统提示词 3 个字符，消息仍为 0。
    fireEvent.change(systemInput, { target: { value: 'abc' } });
    expect(systemCount()).toBe('系统提示词字符数：3');
    expect(messageCount()).toBe('消息字符数：0');
    expect(systemInput.value).toBe('abc');

    // 粘贴：消息 5 个字符，系统提示词计数不受影响。
    fireEvent.change(messageInput, { target: { value: 'hello' } });
    expect(messageCount()).toBe('消息字符数：5');
    expect(systemCount()).toBe('系统提示词字符数：3');

    // 删除中间字符：消息 4 个字符。
    fireEvent.change(messageInput, { target: { value: 'helo' } });
    expect(messageCount()).toBe('消息字符数：4');

    // 清空各自回到 0，且不改变另一区。
    fireEvent.change(systemInput, { target: { value: '' } });
    expect(systemCount()).toBe('系统提示词字符数：0');
    expect(messageCount()).toBe('消息字符数：4');
    fireEvent.change(messageInput, { target: { value: '' } });
    expect(messageCount()).toBe('消息字符数：0');
    expect(systemCount()).toBe('系统提示词字符数：0');

    // 计数只在本地草稿上派生：未填 Key、未发送，也没有发起模型调用或额外读取。
    expect(fetchMock).not.toHaveBeenCalled();
    expect(screen.getByText('尚未调用')).toBeTruthy();
    expect((screen.getByRole('button', { name: '发送' }) as HTMLButtonElement).disabled).toBe(false);
    expect((screen.getByLabelText('消息', { exact: true }) as HTMLTextAreaElement).required).toBe(true);
    expect(systemInput.value).toBe('');
    expect(messageInput.value).toBe('');
  });

  it('按 Unicode 码点计数：中😀A 为 3，追加换行和空格为 5，单换行为 1', async () => {
    const fetchMock = stubFetch([]);
    await readyPlayground();
    const messageInput = screen.getByLabelText('消息', { exact: true }) as HTMLTextAreaElement;

    // 无需填写 Key 或发送即可查看。
    expect((screen.getByLabelText('应用API Key（不会保存）') as HTMLInputElement).value).toBe('');
    fireEvent.change(messageInput, { target: { value: '中😀A' } });
    expect(messageCount()).toBe('消息字符数：3');
    expect(messageInput.value).toBe('中😀A');

    // 追加一个换行和一个空格，空白按码点保留。
    fireEvent.change(messageInput, { target: { value: '中😀A\n ' } });
    expect(messageCount()).toBe('消息字符数：5');
    expect(messageInput.value).toBe('中😀A\n ');

    // 单独的换行计 1；系统提示词使用同一规则且不改消息计数。
    fireEvent.change(messageInput, { target: { value: '\n' } });
    expect(messageCount()).toBe('消息字符数：1');
    fireEvent.change(screen.getByLabelText('系统提示词（可留空）'), { target: { value: '中😀A\n ' } });
    expect(systemCount()).toBe('系统提示词字符数：5');
    expect(messageCount()).toBe('消息字符数：1');

    // 组合重音不合并为字素簇：e + U+0301 计 2。
    fireEvent.change(messageInput, { target: { value: 'é' } });
    expect(messageCount()).toBe('消息字符数：2');
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('编辑草稿保留既有发送校验、正文与导出行为', async () => {
    const fetchMock = stubFetch([]);
    const stub = await readyPlayground();
    const download = stubDownload();
    const systemInput = screen.getByLabelText('系统提示词（可留空）') as HTMLTextAreaElement;
    const messageInput = screen.getByLabelText('消息', { exact: true }) as HTMLTextAreaElement;
    fireEvent.change(systemInput, { target: { value: '系统草稿' } });
    fireEvent.change(messageInput, { target: { value: '消息草稿' } });
    expect(systemCount()).toBe('系统提示词字符数：4');
    expect(messageCount()).toBe('消息字符数：4');

    // 发送条件不变：缺 Key 仍在本地拒绝，不调用网关。
    await waitFor(() => expect(screen.getByLabelText('公共模型名').textContent).toContain('chat-a'));
    fireEvent.change(screen.getByLabelText('公共模型名'), { target: { value: 'chat-a' } });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    expect(screen.getByText('请先输入应用 API Key')).toBeTruthy();
    expect(fetchMock).not.toHaveBeenCalled();
    // 编辑不改写正文。
    expect(systemInput.value).toBe('系统草稿');
    expect(messageInput.value).toBe('消息草稿');
    // 已发送轮次为空时导出行为不变：只提示，不创建下载。
    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    expect(stub.value.notice).toHaveBeenCalledWith('当前会话没有可导出的对话');
    expect(download.createObjectURL).not.toHaveBeenCalled();
    expect(download.anchorClick).not.toHaveBeenCalled();
    expect(fetchMock).not.toHaveBeenCalled();
  });
});

describe('Playground 清空消息', () => {
  const messageCount = () => document.getElementById('call-message-count')?.textContent ?? null;

  it('清空混合草稿、计数归零并恢复焦点，空草稿禁用、重新输入恢复', async () => {
    const fetchMock = stubFetch([]);
    await readyPlayground();
    const messageInput = screen.getByLabelText('消息', { exact: true }) as HTMLTextAreaElement;
    const clearButton = screen.getByRole('button', { name: '清空消息' }) as HTMLButtonElement;
    expect(clearButton.type).toBe('button');
    expect(clearButton.getAttribute('aria-controls')).toBe('call-message');
    expect(clearButton.disabled).toBe(true);
    expect(messageCount()).toBe('消息字符数：0');

    // 换行、空白和代理对 emoji 都随整段草稿清空，计数回到 0。
    fireEvent.change(messageInput, { target: { value: '中😀A\n ' } });
    expect(messageCount()).toBe('消息字符数：5');
    expect(clearButton.disabled).toBe(false);
    clearButton.focus();
    fireEvent.click(clearButton);
    expect(messageInput.value).toBe('');
    expect(messageCount()).toBe('消息字符数：0');
    expect(document.activeElement).toBe(messageInput);
    expect(clearButton.disabled).toBe(true);
    // 焦点在消息框内可直接继续编辑。
    fireEvent.change(messageInput, { target: { value: '继续' } });
    expect(messageCount()).toBe('消息字符数：2');
    expect(clearButton.disabled).toBe(false);

    // 纯空白草稿仍视为非空，可清空。
    fireEvent.change(messageInput, { target: { value: '\n ' } });
    expect(clearButton.disabled).toBe(false);
    fireEvent.click(clearButton);
    expect(messageInput.value).toBe('');
    expect(document.activeElement).toBe(messageInput);
    expect(clearButton.disabled).toBe(true);

    // 键盘激活（Enter 与 Space）走同一清空路径。
    const user = userEvent.setup();
    fireEvent.change(messageInput, { target: { value: '键盘 😀' } });
    clearButton.focus();
    await user.keyboard('{Enter}');
    expect(messageInput.value).toBe('');
    expect(messageCount()).toBe('消息字符数：0');
    expect(document.activeElement).toBe(messageInput);
    expect(clearButton.disabled).toBe(true);
    fireEvent.change(messageInput, { target: { value: '空格' } });
    clearButton.focus();
    await user.keyboard(' ');
    expect(messageInput.value).toBe('');
    expect(document.activeElement).toBe(messageInput);
    expect(clearButton.disabled).toBe(true);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('只清空当前草稿，保留系统提示词、参数与已完成轮次，不提交也不发请求', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    const stub = await readyPlayground();
    const download = stubDownload();
    await fillBasics();
    const systemInput = screen.getByLabelText('系统提示词（可留空）') as HTMLTextAreaElement;
    const modelSelect = screen.getByLabelText('公共模型名') as HTMLSelectElement;
    const temperatureInput = screen.getByLabelText('温度（0–2，可留空）') as HTMLInputElement;
    const maxTokensInput = screen.getByLabelText('最大输出长度（正整数，可留空）') as HTMLInputElement;
    const streamInput = screen.getByLabelText('SSE流式', { exact: true }) as HTMLInputElement;
    const messageInput = screen.getByLabelText('消息', { exact: true }) as HTMLTextAreaElement;
    const clearButton = screen.getByRole('button', { name: '清空消息' }) as HTMLButtonElement;
    fireEvent.change(systemInput, { target: { value: '保留系统提示词' } });
    fireEvent.change(temperatureInput, { target: { value: '0.7' } });
    fireEvent.change(maxTokensInput, { target: { value: '128' } });
    await sendNonStreaming(handlers, '第一轮问题', '第一轮答复', 'req-1');
    fireEvent.click(streamInput);
    expect(fetchMock).toHaveBeenCalledTimes(1);

    fireEvent.change(messageInput, { target: { value: '待发草稿 😀\n' } });
    expect(messageCount()).toBe('消息字符数：7');
    const form = document.getElementById('call-form') as HTMLFormElement;
    const submitSpy = vi.fn();
    form.addEventListener('submit', submitSpy);
    clearButton.focus();
    fireEvent.click(clearButton);
    form.removeEventListener('submit', submitSpy);

    expect(messageInput.value).toBe('');
    expect(messageCount()).toBe('消息字符数：0');
    expect(document.activeElement).toBe(messageInput);
    expect(submitSpy).not.toHaveBeenCalled();
    expect(systemInput.value).toBe('保留系统提示词');
    expect(modelSelect.value).toBe('chat-a');
    expect(temperatureInput.value).toBe('0.7');
    expect(maxTokensInput.value).toBe('128');
    expect(streamInput.checked).toBe(true);
    expect(screen.getByText('第一轮问题')).toBeTruthy();
    expect(screen.getByText('第一轮答复')).toBeTruthy();
    expect(document.querySelectorAll('#call-output .round').length).toBe(1);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(stub.value.notice).not.toHaveBeenCalled();

    // 导出仍使用已完成轮次，且清空消息不发请求。
    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    await waitFor(() => expect(download.blobs.length).toBe(1));
    const exported = await download.blobs[0].text();
    expect(exported).toContain('**用户**\n\n第一轮问题');
    expect(exported).toContain('**模型**\n\n第一轮答复');
    expect(fetchMock).toHaveBeenCalledTimes(1);

    // 清空后的空草稿仍触发既有必填校验，不调用模型。
    fireEvent.submit(form);
    expect(screen.getByText('请输入消息')).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(document.querySelectorAll('#call-output .round').length).toBe(1);

    // 清空对话仍只重置轮次，保留输入区与参数。
    fireEvent.click(screen.getByRole('button', { name: '清空对话' }));
    await waitFor(() => expect(screen.getByText('尚未调用')).toBeTruthy());
    expect(systemInput.value).toBe('保留系统提示词');
    expect(modelSelect.value).toBe('chat-a');
    expect(temperatureInput.value).toBe('0.7');
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });
});

describe('Playground 选择已有 Key', () => {
  const tenantModels = [
    { alias: 'chat-a', enabled: true, kind: 'chat' },
    { alias: 'chat-b', enabled: true, kind: 'chat' },
    { alias: 'embed-b', enabled: true, kind: 'embeddings' },
  ];
  // `usable` and `chat_models` are the server-derived facts; the lifecycle and
  // grant fields remain in the payload for the Keys page but the Playground
  // must not consume them.
  const selectedKeys = [
    { id: 'key-a', name: 'Alpha', application: 'app', hint: 'mr_alpha', enabled: true, revoked: false, expires_at: null, models: ['chat-a'], usable: true, chat_models: ['chat-a'] },
    { id: 'key-b', name: 'Beta', application: 'app', hint: 'mr_beta', enabled: true, revoked: false, expires_at: null, models: ['chat-a', 'chat-b', 'embed-b'], usable: true, chat_models: ['chat-a', 'chat-b'] },
    { id: 'key-empty', name: 'Empty', application: 'app', hint: 'mr_empty', enabled: true, revoked: false, expires_at: null, models: ['embed-b'], usable: true, chat_models: [] },
    { id: 'key-revoked', name: 'Revoked', application: 'app', hint: 'mr_revoked', enabled: true, revoked: true, expires_at: null, models: ['chat-a'], usable: false, chat_models: ['chat-a'] },
    { id: 'key-disabled', name: 'Disabled', application: 'app', hint: 'mr_disabled', enabled: false, revoked: false, expires_at: null, models: ['chat-a'], usable: false, chat_models: ['chat-a'] },
    { id: 'key-expired', name: 'Expired', application: 'app', hint: 'mr_expired', enabled: true, revoked: false, expires_at: '2020-01-01T00:00:00Z', models: ['chat-a'], usable: false, chat_models: ['chat-a'] },
  ];

  async function chooseExisting() {
    fireEvent.click(screen.getByRole('radio', { name: '选择已有 Key' }));
    await waitFor(() => expect((screen.getByLabelText('已有 Key') as HTMLSelectElement).disabled).toBe(false));
  }

  it('默认手工输入；选择来源只列出当前租户可用 Key 并标注无模型项', async () => {
    const stub = consoleStub({ tenant: 'tenant-1', keys: selectedKeys, tenantCatalog: tenantModels });
    await readyPlayground(stub);
    expect((screen.getByRole('radio', { name: '手工输入 Key' }) as HTMLInputElement).checked).toBe(true);
    expect(screen.getByText('本次调用来源：手工输入的应用 API Key')).toBeTruthy();
    await chooseExisting();
    await waitFor(() => expect(screen.getByLabelText('已有 Key').textContent).toContain('Alpha'));
    const select = screen.getByLabelText('已有 Key') as HTMLSelectElement;
    const values = [...select.querySelectorAll('option')].map(option => option.value);
    expect(values).toContain('key-a');
    expect(values).toContain('key-b');
    expect(values).toContain('key-empty');
    expect(values).not.toContain('key-revoked');
    expect(values).not.toContain('key-disabled');
    expect(values).not.toContain('key-expired');
    const empty = select.querySelector('option[value="key-empty"]') as HTMLOptionElement;
    expect(empty.disabled).toBe(true);
    expect(empty.textContent).toContain('无可用 chat 模型');
  });

  it('可用性与可调用模型只取服务端派生字段，不在页面重算生命周期或授权', async () => {
    const serverDerived = [
      // 生命周期字段看起来不可用，但服务端判定可用：页面必须按服务端结论展示。
      { id: 'key-server-usable', name: 'Server Usable', application: 'app', hint: 'mr_su', enabled: false, revoked: true, expires_at: '2020-01-01T00:00:00Z', models: ['chat-a'], usable: true, chat_models: ['chat-b'] },
      // 生命周期字段看起来可用，但服务端判定不可用：页面必须隐藏。
      { id: 'key-server-unusable', name: 'Server Unusable', application: 'app', hint: 'mr_sn', enabled: true, revoked: false, expires_at: null, models: ['chat-a'], usable: false, chat_models: ['chat-a'] },
      // key.models 与模型目录都不决定授权：页面只认 chat_models。
      { id: 'key-server-nochat', name: 'Server No Chat', application: 'app', hint: 'mr_nc', models: ['chat-a'], usable: true, chat_models: [] },
    ];
    const stub = consoleStub({ tenant: 'tenant-1', keys: serverDerived, tenantCatalog: tenantModels });
    await readyPlayground(stub);
    await chooseExisting();
    await waitFor(() => expect(screen.getByLabelText('已有 Key').textContent).toContain('Server Usable'));
    const select = screen.getByLabelText('已有 Key') as HTMLSelectElement;
    const values = [...select.querySelectorAll('option')].map(option => option.value);
    expect(values).toContain('key-server-usable');
    expect(values).not.toContain('key-server-unusable');
    const noChat = select.querySelector('option[value="key-server-nochat"]') as HTMLOptionElement;
    expect(noChat.disabled).toBe(true);
    expect(noChat.textContent).toContain('无可用 chat 模型');
    fireEvent.change(select, { target: { value: 'key-server-usable' } });
    await waitFor(() => expect(screen.getByLabelText('公共模型名').textContent).toContain('chat-b'));
    const modelSelect = screen.getByLabelText('公共模型名') as HTMLSelectElement;
    expect(modelSelect.querySelector('option[value="chat-a"]')).toBeNull();
  });

  it('模型下拉服从所选 Key 的授权，切换 Key 时清空无权模型', async () => {
    const stub = consoleStub({ tenant: 'tenant-1', keys: selectedKeys, tenantCatalog: tenantModels });
    await readyPlayground(stub);
    await chooseExisting();
    fireEvent.change(screen.getByLabelText('已有 Key'), { target: { value: 'key-b' } });
    await waitFor(() => expect(screen.getByLabelText('公共模型名').textContent).toContain('chat-b'));
    expect((screen.getByLabelText('公共模型名') as HTMLSelectElement).querySelector('option[value="embed-b"]')).toBeNull();
    fireEvent.change(screen.getByLabelText('公共模型名'), { target: { value: 'chat-b' } });
    expect((screen.getByLabelText('公共模型名') as HTMLSelectElement).value).toBe('chat-b');
    fireEvent.change(screen.getByLabelText('已有 Key'), { target: { value: 'key-a' } });
    await waitFor(() => expect((screen.getByLabelText('公共模型名') as HTMLSelectElement).value).toBe(''));
    expect((screen.getByLabelText('公共模型名') as HTMLSelectElement).querySelector('option[value="chat-b"]')).toBeNull();
  });

  it('选择路径只发送 Key ID、CSRF 与会话 Cookie，流式与用量复用同一路径', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    const stub = consoleStub({ tenant: 'tenant-1', keys: selectedKeys, tenantCatalog: tenantModels });
    await readyPlayground(stub);
    await chooseExisting();
    fireEvent.change(screen.getByLabelText('已有 Key'), { target: { value: 'key-b' } });
    await waitFor(() => expect(screen.getByLabelText('公共模型名').textContent).toContain('chat-a'));
    fireEvent.change(screen.getByLabelText('公共模型名'), { target: { value: 'chat-a' } });
    fireEvent.click(screen.getByLabelText('SSE流式', { exact: true }));
    fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: 'selected turn' } });
    const { handler, open } = abortableSse([deltaFrame('selected'), usageFrame() + sseFrame('[DONE]')]);
    handlers.push(handler);
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('selected');
    open();
    await screen.findByText(/共 7 tokens/);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('/admin/api/workspace/playground/chat/completions?tenant=tenant-1');
    expect(init.headers.Authorization).toBeUndefined();
    expect(init.headers['X-Console-Key-ID']).toBe('key-b');
    expect(init.headers['X-CSRF-Token']).toBe('csrf-token');
    expect(init.headers['Idempotency-Key']).toBeTruthy();
    expect(init.credentials).toBe('same-origin');
    expect(jsonBody(init).model).toBe('chat-a');
    expect(JSON.stringify(init.headers)).not.toContain('mr_beta');
  });

  it('选中后 Key 失效显示本地文案，重新读取并换 Key 重发可恢复', async () => {
    const setItemSpy = vi.spyOn(Storage.prototype, 'setItem').mockName('setItem');
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    const stub = consoleStub({ tenant: 'tenant-1', keys: [selectedKeys[0], selectedKeys[1]], tenantCatalog: tenantModels });
    let keyLoads = 0;
    (stub.value.collection as ReturnType<typeof vi.fn>).mockImplementation(async (path: string) => {
      if (path.endsWith('/keys')) {
        keyLoads++;
        return keyLoads === 1 ? [selectedKeys[0], selectedKeys[1]] : [selectedKeys[1]];
      }
      if (path === 'tenant-scope/catalog') return tenantModels;
      return catalog;
    });
    await readyPlayground(stub);
    await chooseExisting();
    await waitFor(() => expect(screen.getByLabelText('已有 Key').textContent).toContain('Alpha'));
    fireEvent.change(screen.getByLabelText('已有 Key'), { target: { value: 'key-a' } });
    await waitFor(() => expect(screen.getByLabelText('公共模型名').textContent).toContain('chat-a'));
    fireEvent.change(screen.getByLabelText('公共模型名'), { target: { value: 'chat-a' } });
    fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: 'first selected turn' } });
    handlers.push(() => new Response(JSON.stringify({ choices: [{ message: { role: 'assistant', content: 'first answer' } }] }), { status: 200, headers: { 'X-Request-ID': 'req-ok' } }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('first answer');
    fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: 'second selected turn' } });
    handlers.push(() => new Response(JSON.stringify({ error: { code: 'unauthorized' } }), { status: 401, headers: { 'X-Request-ID': 'req-revoked' } }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('调用失败：所选 Key 已失效，请重新选择');
    expect(screen.getAllByText(/重新读取列表并选择有效 Key 后重发/).length).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole('button', { name: '重新读取 Key 与模型' }));
    await waitFor(() => expect((screen.getByLabelText('已有 Key') as HTMLSelectElement).querySelector('option[value="key-a"]')).toBeNull());
    expect((screen.getByLabelText('公共模型名') as HTMLSelectElement).value).toBe('');
    fireEvent.change(screen.getByLabelText('已有 Key'), { target: { value: 'key-b' } });
    await waitFor(() => expect(screen.getByLabelText('公共模型名').textContent).toContain('chat-a'));
    fireEvent.change(screen.getByLabelText('公共模型名'), { target: { value: 'chat-a' } });
    handlers.push(init => {
      const body = jsonBody(init);
      expect(body.messages).toEqual([
        { role: 'user', content: 'first selected turn' },
        { role: 'assistant', content: 'first answer' },
        { role: 'user', content: 'second selected turn' },
      ]);
      return new Response(JSON.stringify({ choices: [{ message: { role: 'assistant', content: 'recovered answer' } }], usage: { prompt_tokens: 3, completion_tokens: 4, total_tokens: 7 } }), { status: 200, headers: { 'X-Request-ID': 'req-recovered' } });
    });
    fireEvent.click(screen.getByRole('button', { name: '重发最后一轮' }));
    await screen.findByText('recovered answer');
    expect(fetchMock).toHaveBeenCalledTimes(3);
    // 失败轮保留，重发追加一轮成功；已完成轮仍在页面与后续上下文中。
    expect(document.querySelectorAll('#call-output .round').length).toBe(3);
    expect(screen.getByText('first answer')).toBeTruthy();
    expect(screen.getByText(/共 7 tokens/)).toBeTruthy();
    expect(setItemSpy).not.toHaveBeenCalled();
    setItemSpy.mockRestore();
  });

  it('无请求 ID 的 401 按管理会话失效呈现，不误报 Key 失效', async () => {
    const handlers: Handler[] = [];
    stubFetch(handlers);
    const stub = consoleStub({ tenant: 'tenant-1', keys: [selectedKeys[1]], tenantCatalog: tenantModels });
    await readyPlayground(stub);
    await chooseExisting();
    await waitFor(() => expect(screen.getByLabelText('已有 Key').textContent).toContain('Beta'));
    fireEvent.change(screen.getByLabelText('已有 Key'), { target: { value: 'key-b' } });
    await waitFor(() => expect(screen.getByLabelText('公共模型名').textContent).toContain('chat-a'));
    fireEvent.change(screen.getByLabelText('公共模型名'), { target: { value: 'chat-a' } });
    fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: 'session gone' } });
    handlers.push(() => new Response(JSON.stringify({ error: { code: 'unauthorized' } }), { status: 401 }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('调用失败：管理会话已失效，请刷新页面后重新登录');
  });

  it('读取 Key 列表失败时显式报错并保持在选择来源，重新读取后恢复', async () => {
    const stub = consoleStub({ tenant: 'tenant-1', keys: [selectedKeys[1]], tenantCatalog: tenantModels });
    let keyLoads = 0;
    (stub.value.collection as ReturnType<typeof vi.fn>).mockImplementation(async (path: string) => {
      if (path.endsWith('/keys')) {
        keyLoads++;
        if (keyLoads === 1) throw new Error('controlled key read failure');
        return [selectedKeys[1]];
      }
      if (String(path).includes('catalog')) return tenantModels;
      return catalog;
    });
    await readyPlayground(stub);
    await chooseExisting();
    await screen.findByText(/读取 Key 与模型失败：controlled key read failure/);
    const select = screen.getByLabelText('已有 Key') as HTMLSelectElement;
    // 失败不提供部分列表，也不降级为手输来源。
    expect(select.querySelector('option[value="key-b"]')).toBeNull();
    expect(select.textContent).toContain('读取失败，请重试');
    expect((screen.getByRole('radio', { name: '选择已有 Key' }) as HTMLInputElement).checked).toBe(true);
    expect((screen.getByRole('radio', { name: '手工输入 Key' }) as HTMLInputElement).checked).toBe(false);
    expect((screen.getByLabelText('应用API Key（不会保存）') as HTMLInputElement).disabled).toBe(true);

    fireEvent.click(screen.getByRole('button', { name: '重新读取 Key 与模型' }));
    await waitFor(() => expect((screen.getByLabelText('已有 Key') as HTMLSelectElement).querySelector('option[value="key-b"]')).not.toBeNull());
    expect(screen.queryByText(/读取 Key 与模型失败/)).toBeNull();
    expect(keyLoads).toBe(2);
  });

  it('没有可用 Key 时不提供部分选择，发送给出提示且不发起网关请求', async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal('fetch', fetchMock);
    const stub = consoleStub({ tenant: 'tenant-1', keys: [], tenantCatalog: tenantModels });
    await readyPlayground(stub);
    await chooseExisting();
    const select = screen.getByLabelText('已有 Key') as HTMLSelectElement;
    await waitFor(() => expect(select.textContent).toContain('请选择 Key'));
    expect([...select.querySelectorAll('option')].map(option => option.value)).toEqual(['']);

    fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: 'selected with no keys' } });
    // 模型选择为空且 required：直接提交表单以覆盖本地校验，而不是依赖原生约束校验。
    fireEvent.submit(document.getElementById('call-form') as HTMLFormElement);
    await screen.findByText('请先选择可用的 Key');
    expect(fetchMock).not.toHaveBeenCalled();
    expect(document.querySelectorAll('#call-output .round').length).toBe(0);
  });

  it('财务角色只保留手工路径；平台未选租户时提示先选租户且不读取 Key', async () => {
    const finance = consoleStub({ tenant: 'tenant-1', role: 'finance', keys: selectedKeys, tenantCatalog: tenantModels });
    const view = render(
      <ConsoleContext.Provider value={finance.value}>
        <PlaygroundPage />
      </ConsoleContext.Provider>,
    );
    await waitFor(() => expect(finance.value.collection).toHaveBeenCalled());
    expect((screen.getByRole('radio', { name: '选择已有 Key' }) as HTMLInputElement).disabled).toBe(true);
    expect(screen.getAllByText('当前角色只能手工输入 Key。').length).toBeGreaterThan(0);
    view.unmount();

    const platform = consoleStub({ tenant: '', role: 'administrator', keys: selectedKeys, tenantCatalog: tenantModels });
    render(
      <ConsoleContext.Provider value={platform.value}>
        <PlaygroundPage />
      </ConsoleContext.Provider>,
    );
    await waitFor(() => expect(platform.value.collection).toHaveBeenCalled());
    fireEvent.click(screen.getByRole('radio', { name: '选择已有 Key' }));
    await screen.findByText('请先选择租户后再选择 Key。');
    const calls = (platform.value.collection as ReturnType<typeof vi.fn>).mock.calls.map(call => call[0]);
    expect(calls.some(path => String(path).endsWith('/keys'))).toBe(false);
  });
});

describe('Playground 重新生成与回答版本', () => {
  const jsonReply = (content: string, requestId: string, usage = { prompt_tokens: 3, completion_tokens: 4, total_tokens: 7 }): Handler =>
    () => new Response(JSON.stringify({ choices: [{ message: { role: 'assistant', content } }], usage }), { status: 200, headers: { 'X-Request-ID': requestId } });

  async function sendWithReply(handlers: Handler[], reply: string, requestId: string, usage?: {prompt_tokens: number; completion_tokens: number; total_tokens: number}) {
    handlers.push(() => new Response(JSON.stringify({ choices: [{ message: { role: 'assistant', content: reply } }], usage: usage ?? { prompt_tokens: 3, completion_tokens: 4, total_tokens: 7 } }), { status: 200, headers: { 'X-Request-ID': requestId } }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => {
      const rendered = document.querySelectorAll('#call-output .round');
      expect(rendered[rendered.length - 1]?.getAttribute('data-status')).toBe('complete');
      expect(rendered[rendered.length - 1]?.textContent).toContain(reply);
    });
  }

  it('仅完整成功轮提供重新生成与计量提示，配置无效时禁用并说明原因', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    expect(screen.queryByRole('button', { name: '重新生成最后一轮' })).toBeNull();
    await sendWithReply(handlers, 'first answer', 'req-1');
    const regenerate = screen.getByRole('button', { name: '重新生成最后一轮' }) as HTMLButtonElement;
    expect(regenerate.disabled).toBe(false);
    expect(regenerate.getAttribute('aria-describedby')).toBe('call-regenerate-hint');
    expect(document.getElementById('call-regenerate-hint')?.textContent).toContain('新的独立调用并按实际请求计量');
    expect(document.getElementById('call-regenerate-hint')?.textContent).toContain('不会自动重试');

    // Missing key blocks locally with a visible reason, never a gateway call.
    fireEvent.change(screen.getByLabelText('应用API Key（不会保存）'), { target: { value: '   ' } });
    await waitFor(() => expect((screen.getByRole('button', { name: '重新生成最后一轮' }) as HTMLButtonElement).disabled).toBe(true));
    expect(screen.getByText('无法重新生成：请先输入应用 API Key')).toBeTruthy();
    fireEvent.change(screen.getByLabelText('应用API Key（不会保存）'), { target: { value: 'sk-session-key' } });
    fireEvent.change(screen.getByLabelText('温度（0–2，可留空）'), { target: { value: '9' } });
    await waitFor(() => expect((screen.getByRole('button', { name: '重新生成最后一轮' }) as HTMLButtonElement).disabled).toBe(true));
    expect(screen.getByText('无法重新生成：温度必须是 0–2 之间的数值')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '重新生成最后一轮' }));
    expect(fetchMock).toHaveBeenCalledTimes(1);
    fireEvent.change(screen.getByLabelText('温度（0–2，可留空）'), { target: { value: '' } });
    fireEvent.change(screen.getByLabelText('公共模型名'), { target: { value: '' } });
    await waitFor(() => expect((screen.getByRole('button', { name: '重新生成最后一轮' }) as HTMLButtonElement).disabled).toBe(true));
    expect(screen.getByText('无法重新生成：请先选择模型')).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('普通响应重新生成使用原问题、原系统快照与此前所选版本，新版完成后选中并可切换', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    const download = stubDownload();
    await fillBasics();
    fireEvent.change(screen.getByLabelText('系统提示词（可留空）'), { target: { value: 'original system' } });
    await sendWithReply(handlers, 'answer one', 'req-1');
    // Modify form drafts: they must neither enter the regenerate request nor be cleared.
    fireEvent.change(screen.getByLabelText('系统提示词（可留空）'), { target: { value: 'edited system' } });
    fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: 'unsent draft' } });
    fireEvent.change(screen.getByLabelText('温度（0–2，可留空）'), { target: { value: '0.7' } });

    handlers.push(init => {
      expect((init?.headers as Record<string, string>).Authorization).toBe('Bearer sk-session-key');
      expect(jsonBody(init)).toEqual({
        model: 'chat-a',
        messages: [{ role: 'system', content: 'original system' }, { role: 'user', content: 'turn one' }],
        stream: false,
        temperature: 0.7,
      });
      return new Response(JSON.stringify({
        choices: [{ message: { role: 'assistant', content: 'answer two' } }],
        usage: { prompt_tokens: 5, completion_tokens: 6, total_tokens: 11 },
      }), { status: 200, headers: { 'X-Request-ID': 'req-2' } });
    });
    fireEvent.click(screen.getByRole('button', { name: '重新生成最后一轮' }));
    await screen.findByText('answer two');
    expect(fetchMock).toHaveBeenCalledTimes(2);
    const firstHeaders = fetchMock.mock.calls[0][1].headers;
    const secondHeaders = fetchMock.mock.calls[1][1].headers;
    expect(secondHeaders['Idempotency-Key']).toBeTruthy();
    expect(secondHeaders['Idempotency-Key']).not.toBe(firstHeaders['Idempotency-Key']);
    expect(screen.getByText('第 2 版 / 共 2 版')).toBeTruthy();
    expect(screen.getByRole('button', { name: '重发最后一轮' })).toHaveProperty('disabled', true);
    expect((screen.getByLabelText('消息', { exact: true }) as HTMLTextAreaElement).value).toBe('unsent draft');
    expect((screen.getByLabelText('系统提示词（可留空）') as HTMLTextAreaElement).value).toBe('edited system');
    const round = document.querySelector('#call-output .round') as HTMLElement;
    expect(round.getAttribute('data-status')).toBe('complete');
    expect(round.getAttribute('data-request-id')).toBe('req-2');
    expect(round.textContent).toContain('请求 req-2');
    expect(round.textContent).toContain('输入 5 · 输出 6 · 共 11 tokens');
    expect(round.textContent).not.toContain('answer one');

    // Switching versions is local only: no new request, meta and request ID follow.
    fireEvent.click(screen.getByRole('button', { name: '上一版' }));
    expect(screen.getByText('第 1 版 / 共 2 版')).toBeTruthy();
    expect(round.textContent).toContain('answer one');
    expect(round.textContent).not.toContain('answer two');
    expect(round.getAttribute('data-request-id')).toBe('req-1');
    expect(round.textContent).toContain('请求 req-1');
    expect(round.textContent).toContain('输入 3 · 输出 4 · 共 7 tokens');
    expect((screen.getByRole('button', { name: '上一版' }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: '下一版' }) as HTMLButtonElement).disabled).toBe(false);
    expect(fetchMock).toHaveBeenCalledTimes(2);

    fireEvent.click(screen.getByRole('button', { name: '下一版' }));
    expect(screen.getByText('第 2 版 / 共 2 版')).toBeTruthy();
    expect(round.textContent).toContain('answer two');
    expect(round.getAttribute('data-request-id')).toBe('req-2');
    expect((screen.getByRole('button', { name: '下一版' }) as HTMLButtonElement).disabled).toBe(true);
    expect(fetchMock).toHaveBeenCalledTimes(2);

    // Export follows the visible selection and never leaks alternatives or metadata.
    fireEvent.click(screen.getByRole('button', { name: '上一版' }));
    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    await waitFor(() => expect(download.blobs.length).toBe(1));
    const exported = await download.blobs[0].text();
    expect(exported).toBe('# Playground 对话\n\n## 第 1 轮\n\n**用户**\n\nturn one\n\n**模型**\n\nanswer one\n');
    expect(exported).not.toContain('answer two');
    expect(exported).not.toContain('original system');
    expect(exported).not.toContain('sk-session-key');
    expect(exported).not.toContain('req-1');
  });

  it('SSE 重新生成保留原版与独立状态，期间不渲染半成品且重复点击只发一次', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    fireEvent.click(screen.getByLabelText('SSE流式', { exact: true }));
    handlers.push(() => new Response(new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(encoder.encode(deltaFrame('sse one') + usageFrame() + sseFrame('[DONE]')));
        controller.close();
      },
    }), { status: 200, headers: { 'Content-Type': 'text/event-stream', 'X-Request-ID': 'req-sse-1' } }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('sse one');
    await screen.findByText(/请求 req-sse-1/);

    const { handler, open } = abortableSse([deltaFrame('fresh '), deltaFrame('answer') + usageFrame() + sseFrame('[DONE]')], 'req-sse-2');
    handlers.push(init => {
      const body = jsonBody(init);
      expect(body.stream).toBe(true);
      expect(body.stream_options).toEqual({ include_usage: true });
      expect(body.messages).toEqual([{ role: 'user', content: 'turn one' }]);
      return handler(init);
    });
    const regenerate = screen.getByRole('button', { name: '重新生成最后一轮' });
    fireEvent.click(regenerate);
    fireEvent.click(regenerate);
    await screen.findByText('正在重新生成…完整成功前不会替换当前版本。');
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(screen.getByText('第 1 版 / 共 1 版')).toBeTruthy();
    expect(screen.getByText('sse one')).toBeTruthy();
    expect(screen.queryByText(/fresh/)).toBeNull();
    expect((screen.getByRole('button', { name: '正在重新生成…' }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: '清空对话' }) as HTMLButtonElement).disabled).toBe(true);
    open();
    await screen.findByText('fresh answer');
    expect(screen.getByText('第 2 版 / 共 2 版')).toBeTruthy();
    expect(screen.getByText(/请求 req-sse-2/)).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledTimes(2);
    fireEvent.click(screen.getByRole('button', { name: '上一版' }));
    expect(screen.getByText('sse one')).toBeTruthy();
    expect(screen.getByText(/请求 req-sse-1/)).toBeTruthy();
  });

  it('追问只携带所选版本一次并锁定旧轮，后续失败也不解锁；导出只含所选版本', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    const download = stubDownload();
    await fillBasics();
    fireEvent.change(screen.getByLabelText('系统提示词（可留空）'), { target: { value: 'system one' } });
    await sendWithReply(handlers, 'answer one', 'req-1');
    handlers.push(jsonReply('answer two', 'req-2'));
    fireEvent.click(screen.getByRole('button', { name: '重新生成最后一轮' }));
    await screen.findByText('answer two');
    fireEvent.click(screen.getByRole('button', { name: '上一版' }));
    expect(screen.getByText('第 1 版 / 共 2 版')).toBeTruthy();
    // System prompt edits only apply to the next new round.
    fireEvent.change(screen.getByLabelText('系统提示词（可留空）'), { target: { value: 'system two' } });
    fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: 'follow up question' } });
    handlers.push(init => {
      const body = jsonBody(init);
      expect(body.messages).toEqual([
        { role: 'system', content: 'system two' },
        { role: 'user', content: 'turn one' },
        { role: 'assistant', content: 'answer one' },
        { role: 'user', content: 'follow up question' },
      ]);
      return new Response(JSON.stringify({ choices: [{ message: { role: 'assistant', content: 'follow answer' } }], usage: { prompt_tokens: 1, completion_tokens: 2, total_tokens: 3 } }), { status: 200, headers: { 'X-Request-ID': 'req-3' } });
    });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('follow answer');
    expect(fetchMock).toHaveBeenCalledTimes(3);
    const rounds = [...document.querySelectorAll('#call-output .round')];
    expect(rounds).toHaveLength(2);
    expect(rounds[0].textContent).toContain('第 1 版 / 共 2 版（已固定）');
    expect(rounds[0].textContent).toContain('answer one');
    expect(rounds[0].textContent).not.toContain('answer two');
    expect(screen.queryByRole('button', { name: '上一版' })).toBeNull();
    expect(screen.queryByRole('button', { name: '下一版' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    await waitFor(() => expect(download.blobs.length).toBe(1));
    const exported = await download.blobs[0].text();
    expect(exported).toBe(
      '# Playground 对话\n' +
      '\n## 第 1 轮\n\n**用户**\n\nturn one\n\n**模型**\n\nanswer one\n' +
      '\n## 第 2 轮\n\n**用户**\n\nfollow up question\n\n**模型**\n\nfollow answer\n',
    );
    expect(exported).not.toContain('answer two');
    expect(exported).not.toContain('system two');
    expect(exported).not.toContain('sk-session-key');
    expect(exported).not.toContain('req-2');
  });

  it('追问轮创建即锁定旧轮，即使新轮随后失败也不回退锁定', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    await sendWithReply(handlers, 'answer one', 'req-1');
    handlers.push(jsonReply('answer two', 'req-2'));
    fireEvent.click(screen.getByRole('button', { name: '重新生成最后一轮' }));
    await screen.findByText('answer two');
    expect(screen.getByText('第 2 版 / 共 2 版')).toBeTruthy();
    fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: 'failing follow up' } });
    handlers.push(() => new Response(JSON.stringify({ error: { code: 'upstream_attempts_exhausted' } }), { status: 502, headers: { 'X-Request-ID': 'req-fail' } }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText(/调用失败：/);
    expect(fetchMock).toHaveBeenCalledTimes(3);
    const rounds = [...document.querySelectorAll('#call-output .round')];
    expect(rounds[0].textContent).toContain('第 2 版 / 共 2 版（已固定）');
    expect(rounds[0].textContent).toContain('answer two');
    expect(screen.queryByRole('button', { name: '上一版' })).toBeNull();
  });

  it('重新生成 HTTP 失败保留原版本、选中项与草稿，不自动重试，可手动重试成功', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    await fillBasics();
    await sendWithReply(handlers, 'answer one', 'req-1');
    handlers.push(jsonReply('answer two', 'req-2'));
    fireEvent.click(screen.getByRole('button', { name: '重新生成最后一轮' }));
    await screen.findByText('answer two');
    fireEvent.click(screen.getByRole('button', { name: '上一版' }));
    fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: 'draft kept' } });
    fireEvent.change(screen.getByLabelText('系统提示词（可留空）'), { target: { value: 'edited kept' } });
    handlers.push(() => new Response(JSON.stringify({ error: { code: 'upstream_attempts_exhausted' } }), { status: 502, headers: { 'X-Request-ID': 'req-regen-fail' } }));
    fireEvent.click(screen.getByRole('button', { name: '重新生成最后一轮' }));
    await screen.findByText(/重新生成失败：已尝试全部上游仍失败/);
    expect(screen.getByText('Request ID：req-regen-fail')).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledTimes(3);
    expect(screen.getByText('第 1 版 / 共 2 版')).toBeTruthy();
    const round = document.querySelector('#call-output .round') as HTMLElement;
    expect(round.textContent).toContain('answer one');
    expect(round.textContent).not.toContain('answer two');
    expect(round.getAttribute('data-request-id')).toBe('req-1');
    expect((screen.getByLabelText('消息', { exact: true }) as HTMLTextAreaElement).value).toBe('draft kept');
    expect((screen.getByLabelText('系统提示词（可留空）') as HTMLTextAreaElement).value).toBe('edited kept');
    await new Promise(resolve => setTimeout(resolve, 20));
    expect(fetchMock).toHaveBeenCalledTimes(3);

    handlers.push(jsonReply('answer three', 'req-3'));
    fireEvent.click(screen.getByRole('button', { name: '重新生成最后一轮' }));
    await screen.findByText('answer three');
    expect(fetchMock).toHaveBeenCalledTimes(4);
    expect(screen.getByText('第 3 版 / 共 3 版')).toBeTruthy();
    expect(round.textContent).toContain('answer three');
    expect(round.textContent).toContain('请求 req-3');
    expect((screen.getByLabelText('消息', { exact: true }) as HTMLTextAreaElement).value).toBe('draft kept');
  });

  it('重新生成流中断与主动停止都不创建版本，不混入上下文或导出', async () => {
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    await readyPlayground();
    const download = stubDownload();
    await fillBasics();
    await sendWithReply(handlers, 'answer one', 'req-1');
    fireEvent.click(screen.getByLabelText('SSE流式', { exact: true }));
    handlers.push(() => new Response(new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(encoder.encode(deltaFrame('bad partial') + sseFrame(JSON.stringify({ error: { code: 'upstream_protocol_error' } }))));
        controller.close();
      },
    }), { status: 200, headers: { 'Content-Type': 'text/event-stream', 'X-Request-ID': 'req-bad' } }));
    fireEvent.click(screen.getByRole('button', { name: '重新生成最后一轮' }));
    await screen.findByText(/重新生成失败：上游响应不符合协议/);
    expect(screen.getByText('Request ID：req-bad')).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(screen.queryByText('bad partial')).toBeNull();
    expect(screen.getByText('第 1 版 / 共 1 版')).toBeTruthy();
    expect(screen.getByText('answer one')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '导出 Markdown' }));
    await waitFor(() => expect(download.blobs.length).toBe(1));
    const exportedAfterFailure = await download.blobs[0].text();
    expect(exportedAfterFailure).toBe('# Playground 对话\n\n## 第 1 轮\n\n**用户**\n\nturn one\n\n**模型**\n\nanswer one\n');
    expect(exportedAfterFailure).not.toContain('bad partial');
    expect(exportedAfterFailure).not.toContain('req-bad');

    // A hanging stream stopped mid-way keeps the original version and drafts.
    fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: 'draft surviving stop' } });
    const hanging = abortableSse([deltaFrame('hang partial'), deltaFrame(' never')], 'req-hang');
    handlers.push(hanging.handler);
    fireEvent.click(screen.getByRole('button', { name: '重新生成最后一轮' }));
    await screen.findByText('正在重新生成…完整成功前不会替换当前版本。');
    fireEvent.click(screen.getByRole('button', { name: '停止本地接收（费用可能待确认）' }));
    await screen.findByText('已停止重新生成；原版本保留；费用可能待确认；不自动重试。');
    expect(fetchMock).toHaveBeenCalledTimes(3);
    expect(screen.getByText('第 1 版 / 共 1 版')).toBeTruthy();
    expect(screen.getByText('answer one')).toBeTruthy();
    expect(screen.queryByText(/hang partial/)).toBeNull();
    expect((screen.getByLabelText('消息', { exact: true }) as HTMLTextAreaElement).value).toBe('draft surviving stop');
    await new Promise(resolve => setTimeout(resolve, 20));
    expect(fetchMock).toHaveBeenCalledTimes(3);

    // Next follow-up still carries only the selected, completed version.
    fireEvent.click(screen.getByLabelText('SSE流式', { exact: true }));
    handlers.push(init => {
      expect(jsonBody(init).messages).toEqual([
        { role: 'user', content: 'turn one' },
        { role: 'assistant', content: 'answer one' },
        { role: 'user', content: 'after stop' },
      ]);
      return new Response(JSON.stringify({ choices: [{ message: { role: 'assistant', content: 'next answer' } }] }), { status: 200, headers: { 'X-Request-ID': 'req-next' } });
    });
    fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: 'after stop' } });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('next answer');
    expect(fetchMock).toHaveBeenCalledTimes(4);
  });

  it('选择已有 Key 重新生成前重读：Key 失效或模型未授权明确阻止，仍有效时携带 CSRF/Key ID 并在成功后追加版本', async () => {
    const tenantModels = [
      { alias: 'chat-a', enabled: true, kind: 'chat' },
      { alias: 'chat-b', enabled: true, kind: 'chat' },
    ];
    const keyA = { id: 'key-a', name: 'Alpha', application: 'app', hint: 'mr_alpha', usable: true, chat_models: ['chat-a'] };
    const handlers: Handler[] = [];
    const fetchMock = stubFetch(handlers);
    const stub = consoleStub({ tenant: 'tenant-1', keys: [keyA], tenantCatalog: tenantModels });
    let nextKeys: any[] = [keyA];
    (stub.value.collection as ReturnType<typeof vi.fn>).mockImplementation(async (path: string) => {
      if (path.endsWith('/keys')) return nextKeys;
      if (path === 'tenant-scope/catalog') return tenantModels;
      return catalog;
    });
    await readyPlayground(stub);
    fireEvent.click(screen.getByRole('radio', { name: '选择已有 Key' }));
    await waitFor(() => expect(screen.getByLabelText('已有 Key').textContent).toContain('Alpha'));
    fireEvent.change(screen.getByLabelText('已有 Key'), { target: { value: 'key-a' } });
    await waitFor(() => expect(screen.getByLabelText('公共模型名').textContent).toContain('chat-a'));
    fireEvent.change(screen.getByLabelText('公共模型名'), { target: { value: 'chat-a' } });
    fireEvent.change(screen.getByLabelText('消息', { exact: true }), { target: { value: 'selected question' } });
    handlers.push(() => new Response(JSON.stringify({ choices: [{ message: { role: 'assistant', content: 'selected first' } }] }), { status: 200, headers: { 'X-Request-ID': 'req-s1' } }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('selected first');
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const firstKey = fetchMock.mock.calls[0][1].headers['Idempotency-Key'];

    // Revoked key: refreshed list no longer has it.
    nextKeys = [];
    fireEvent.click(screen.getByRole('button', { name: '重新生成最后一轮' }));
    await screen.findByText('所选 Key 已不可用，请重新选择');
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect((screen.getByLabelText('公共模型名') as HTMLSelectElement).value).toBe('');

    // Restore selection but the grant for chat-a was withdrawn.
    nextKeys = [{ ...keyA, chat_models: ['chat-b'] }];
    fireEvent.click(screen.getByRole('button', { name: '重新读取 Key 与模型' }));
    await waitFor(() => expect(screen.getByLabelText('已有 Key').textContent).toContain('Alpha'));
    fireEvent.change(screen.getByLabelText('已有 Key'), { target: { value: 'key-a' } });
    await waitFor(() => expect(screen.getByLabelText('公共模型名').textContent).toContain('chat-b'));
    // Force a stale model value through state? The select only offers chat-b,
    // so configure a key that lists chat-a then withdraw it on the regenerate re-read.
    nextKeys = [keyA];
    fireEvent.click(screen.getByRole('button', { name: '重新读取 Key 与模型' }));
    await waitFor(() => expect(screen.getByLabelText('公共模型名').textContent).toContain('chat-a'));
    fireEvent.change(screen.getByLabelText('公共模型名'), { target: { value: 'chat-a' } });
    nextKeys = [{ ...keyA, chat_models: ['chat-b'] }];
    fireEvent.click(screen.getByRole('button', { name: '重新生成最后一轮' }));
    await screen.findByText('所选 Key 没有该模型的授权，请重新选择');
    expect(fetchMock).toHaveBeenCalledTimes(1);

    // Valid re-read: dispatch uses the selected-key endpoint and auth headers.
    nextKeys = [keyA];
    fireEvent.click(screen.getByRole('button', { name: '重新读取 Key 与模型' }));
    await waitFor(() => expect(screen.getByLabelText('公共模型名').textContent).toContain('chat-a'));
    fireEvent.change(screen.getByLabelText('公共模型名'), { target: { value: 'chat-a' } });
    handlers.push(init => {
      expect(jsonBody(init).messages).toEqual([{ role: 'user', content: 'selected question' }]);
      return new Response(JSON.stringify({ choices: [{ message: { role: 'assistant', content: 'selected second' } }] }), { status: 200, headers: { 'X-Request-ID': 'req-s2' } });
    });
    fireEvent.click(screen.getByRole('button', { name: '重新生成最后一轮' }));
    await screen.findByText('selected second');
    expect(fetchMock).toHaveBeenCalledTimes(2);
    const [url, init] = fetchMock.mock.calls[1];
    expect(url).toBe('/admin/api/workspace/playground/chat/completions?tenant=tenant-1');
    expect(init.headers.Authorization).toBeUndefined();
    expect(init.headers['X-Console-Key-ID']).toBe('key-a');
    expect(init.headers['X-CSRF-Token']).toBe('csrf-token');
    expect(init.headers['Idempotency-Key']).toBeTruthy();
    expect(init.headers['Idempotency-Key']).not.toBe(firstKey);
    expect(screen.getByText('第 2 版 / 共 2 版')).toBeTruthy();
  });

  it('卸载后挂起的重新生成被中止且新挂载会话为空', async () => {
    const handlers: Handler[] = [];
    stubFetch(handlers);
    const stub = consoleStub();
    const view = render(
      <ConsoleContext.Provider value={stub.value}>
        <PlaygroundPage />
      </ConsoleContext.Provider>,
    );
    await waitFor(() => expect(stub.value.collection).toHaveBeenCalled());
    await fillBasics();
    handlers.push(() => new Response(JSON.stringify({ choices: [{ message: { role: 'assistant', content: 'answer one' } }] }), { status: 200, headers: { 'X-Request-ID': 'req-1' } }));
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText('answer one');
    fireEvent.click(screen.getByLabelText('SSE流式', { exact: true }));
    const hanging = abortableSse([deltaFrame('late partial'), deltaFrame(' late finish') + sseFrame('[DONE]')], 'req-late');
    handlers.push(hanging.handler);
    fireEvent.click(screen.getByRole('button', { name: '重新生成最后一轮' }));
    await screen.findByText('正在重新生成…完整成功前不会替换当前版本。');
    view.unmount();
    hanging.open();
    await new Promise(resolve => setTimeout(resolve, 20));
    const fresh = consoleStub();
    render(
      <ConsoleContext.Provider value={fresh.value}>
        <PlaygroundPage />
      </ConsoleContext.Provider>,
    );
    await waitFor(() => expect(fresh.value.collection).toHaveBeenCalled());
    expect(screen.getByText('尚未调用')).toBeTruthy();
    expect(screen.queryByText(/late partial|late finish/)).toBeNull();
    expect(screen.queryByRole('button', { name: '重新生成最后一轮' })).toBeNull();
  });
});
