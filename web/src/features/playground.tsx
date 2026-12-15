import { useEffect, useRef, useState } from 'react';
import { useConsole } from '../shared/context';
import { errorMessage } from '../shared/errors';
import { requestDetail } from '../requests';
import { usePageReadback } from '../shared/pageReadback';
import { playgroundMarkdownFilename, savePlaygroundMarkdown } from './playground-export';

// 会话内 Key 与对话轮只存在于本页面组件状态：外壳以 pageKey 挂载页面，切页、
// 换租户、刷新或退出都会卸载本组件，Key 与对话随之清空；不写入任何浏览器存储，
// 服务端也没有聊天历史。每次发送都是一次普通网关调用（独立请求 ID、独立计量）。
interface RoundUsage {
  prompt: number | null;
  completion: number | null;
  total: number | null;
}

// One complete, successful answer. Only a fully finished response becomes a
// version; a failed or stopped attempt never enters this list.
interface AnswerVersion {
  assistant: string;
  requestId: string;
  usage: RoundUsage | null;
  durationMs: number | null;
}

// The latest attempt that has not produced a version: the initial response
// while it streams or fails, or a failed/stopped/in-flight regeneration. Its
// partial text is shown only for an initial round with no version yet.
interface Attempt {
  kind: 'initial' | 'regenerate';
  status: 'pending' | 'failed' | 'stopped';
  partial: string;
  requestId: string;
  usage: RoundUsage | null;
  durationMs: number | null;
  errorText: string;
  errorHint: string;
  errorCode: string;
}

interface Round {
  id: number;
  user: string;
  // The system prompt captured when this round was first sent. Regenerating
  // this round always reuses that snapshot, never the current input field.
  systemPrompt: string;
  versions: AnswerVersion[];
  selected: number;
  attempt: Attempt | null;
}

type RoundStatus = 'pending' | 'complete' | 'stopped' | 'failed';

function roundStatus(round: Round): RoundStatus {
  if (round.versions.length > 0) return 'complete';
  return round.attempt?.status ?? 'pending';
}

function selectedVersion(round: Round): AnswerVersion | null {
  return round.versions[round.selected] ?? null;
}

// The selected-key path only ever reads management-safe fields: an opaque key
// ID, display name, application, hint (already shown on the Keys page) and the
// server-derived facts the console renders. `usable` and `chat_models` are
// computed by the server from the same key-lifecycle and key∧tenant grant
// predicates the gateway confirms before dispatch, so this page never
// re-derives either rule. Digests and original secrets are not part of this
// shape and are never requested.
interface KeyChoice {
  id: string;
  name?: string;
  application?: string;
  hint?: string;
  usable?: boolean;
  chat_models?: string[];
}

type CallSource = 'manual' | 'selected';

// gatewayFailure maps a gateway rejection to a readable reason plus a
// correction hint. The 401 stays a playground-local message: the shared
// dictionary keeps its management-session meaning for the rest of the console.
// A selected-key 401 carrying a gateway request ID means the key itself is no
// longer usable; without one the failure happened before the gateway and the
// console session must be refreshed instead.
function gatewayFailure(status: number, code: string, selected: boolean, requestId: string): { text: string; hint: string } {
  if (status === 401 && code === 'unauthorized') {
    if (selected) {
      return requestId
        ? { text: '所选 Key 已失效，请重新选择', hint: 'Key 可能已被撤销、停用或过期；重新读取列表并选择有效 Key 后重发。' }
        : { text: '管理会话已失效，请刷新页面后重新登录', hint: '刷新并重新登录后再试。' };
    }
    return { text: '应用API Key 无效或已停用，请检查后重试', hint: '请就地修改 Key 后重发；已完成的对话会保留。' };
  }
  if (selected && status === 400 && code === 'tenant_required') {
    return { text: '请先选择租户', hint: '' };
  }
  if (selected && status === 403 && (code === 'invalid_csrf' || code === 'untrusted_origin')) {
    return { text: errorMessage(code), hint: '请刷新页面后重试。' };
  }
  if (status === 403) {
    return {
      text: errorMessage(code),
      hint: selected ? '请改用该 Key 已授权的模型、更换 Key，或联系管理员调整授权。' : '请改用已授权模型，或联系管理员调整授权。',
    };
  }
  // Only these two exact codes carry the in-flight rejection contract. Prefix
  // matching would mislabel an unknown tenant_/key_ code as a concurrency stop
  // and make the "never reached upstream" claim without evidence.
  if (code === 'key_concurrency_exceeded' || code === 'tenant_concurrency_exceeded') {
    const reason = code === 'key_concurrency_exceeded'
      ? '在途请求已达上限（该 API Key）。'
      : '在途请求已达租户上限（该租户全部 Key 合计）。';
    return {
      text: reason,
      hint: '本次请求未触达上游，不计入 RPM、TPM 或费用；名额在请求结束后归还，本页不会自动重试，请稍后自行重发。',
    };
  }
  if (status === 429) {
    return { text: errorMessage(code), hint: '请稍后自行重发、调整限额或更换 Key；本页不会自动重试。' };
  }
  return { text: errorMessage(code), hint: '' };
}

interface FailureBody {
  text: string;
  hint: string;
  code: string;
  requestId: string;
}

// classifyFailureBody reads one already-decoded error body and always keeps the
// HTTP status. Only valid JSON carrying a string error.code maps to a known or
// concurrency reason; empty, non-JSON, malformed JSON and code-less JSON stay
// distinct status messages instead of masquerading as a concurrency rejection
// or a success.
function classifyFailureBody(status: number, raw: string, selected: boolean, headerRequestId: string): FailureBody {
  const trimmed = raw.trim();
  if (trimmed === '') {
    return { text: `服务返回 HTTP ${status}（空错误响应）。`, hint: '', code: '', requestId: '' };
  }
  let value: unknown;
  try {
    value = JSON.parse(trimmed);
  } catch {
    const looksStructured = trimmed.startsWith('{') || trimmed.startsWith('[');
    return {
      text: `服务返回 HTTP ${status}（${looksStructured ? '错误响应无法解析' : '错误响应不是 JSON'}）。`,
      hint: '',
      code: '',
      requestId: '',
    };
  }
  // Untrusted JSON is narrowed to the two fields this page reads instead of
  // keeping an `any` escape hatch.
  const payload = typeof value === 'object' && value !== null
    ? (value as { error?: { code?: unknown }; request_id?: unknown })
    : {};
  const code = typeof payload.error?.code === 'string' ? payload.error.code : '';
  const bodyRequestId = typeof payload.request_id === 'string' && payload.request_id ? payload.request_id : '';
  if (!code) {
    return { text: `服务返回 HTTP ${status}（未识别的错误结构）。`, hint: '', code: '', requestId: bodyRequestId };
  }
  // The response header is authoritative for distinguishing a key-level 401
  // from a console-session 401; the body value is only the fallback.
  const failure = gatewayFailure(status, code, selected, headerRequestId || bodyRequestId);
  return { text: failure.text, hint: failure.hint, code, requestId: bodyRequestId };
}

// roundMeta renders one contiguous line so request ID、耗时与用量在界面与
// 旅程断言中都保持单段文本；用量未知不伪造数字（unknown_is_not_zero）。
function metaText(requestId: string, durationMs: number | null, usage: RoundUsage | null): string {
  const usageText = usage
    ? ` · 用量 输入 ${usage.prompt ?? '未知'} · 输出 ${usage.completion ?? '未知'} · 共 ${usage.total ?? '未知'} tokens`
    : ' · 用量未知';
  return `请求 ${requestId || '未知'} · 耗时 ${durationMs === null ? '未知' : `${durationMs} ms`}${usageText}`;
}

function roundMeta(round: Round): string {
  const version = selectedVersion(round);
  if (version) return metaText(version.requestId, version.durationMs, version.usage);
  const attempt = round.attempt;
  return metaText(attempt?.requestId ?? '', attempt?.durationMs ?? null, attempt?.usage ?? null);
}

function roundRequestId(round: Round): string {
  const version = selectedVersion(round);
  if (version) return version.requestId;
  return round.attempt?.requestId ?? '';
}

// 输入区字符数按 Unicode 码点计数（代理对如 emoji 计 1），保留空白与换行，
// 只在本地渲染草稿时派生，不估算 Token 或费用，也不限制输入长度。
function characterCount(value: string): number {
  return Array.from(value).length;
}

type RequestOutcome =
  | { kind: 'complete'; assistant: string; requestId: string; usage: RoundUsage | null; durationMs: number }
  | { kind: 'failed'; requestId: string; usage: RoundUsage | null; durationMs: number; errorText: string; errorHint: string; errorCode: string }
  | { kind: 'stopped'; requestId: string; durationMs: number };

interface RequestConfig {
  usingSelected: boolean;
  keyValue: string;
  modelValue: string;
  temperatureValue: number | undefined;
  maxTokensValue: number | undefined;
  streamValue: boolean;
}

export function PlaygroundPage() {
  const c = useConsole();
  const [initial] = useState(() => c.consumeHandoff());
  const [key, setKey] = useState(initial?.key ?? '');
  const [model, setModel] = useState('');
  const [system, setSystem] = useState('');
  const [message, setMessage] = useState('');
  const [temperature, setTemperature] = useState('');
  const [maxTokens, setMaxTokens] = useState('');
  const [stream, setStream] = useState(false);
  const [rounds, setRounds] = useState<Round[]>([]);
  const [busy, setBusy] = useState(false);
  const [formError, setFormError] = useState('');
  const [chatModels, setChatModels] = useState<string[] | null>(null);
  const [catalogError, setCatalogError] = useState('');
  const [catalogNonce, setCatalogNonce] = useState(0);
  const [handoffHint, setHandoffHint] = useState('');
  // 调用来源与已选 Key 只在本组件内存中：外壳以 pageKey 重挂页面，切租户、
  // 刷新或退出都会清空，不写入任何浏览器存储。
  const [source, setSource] = useState<CallSource>('manual');
  const [availableKeys, setAvailableKeys] = useState<KeyChoice[] | null>(null);
  const [selectedKeyId, setSelectedKeyId] = useState('');
  const [keyChoicesError, setKeyChoicesError] = useState('');
  const [keyChoicesNonce, setKeyChoicesNonce] = useState(0);
  const busyRef = useRef(false);
  const controllerRef = useRef<AbortController | null>(null);
  const messageRef = useRef<HTMLTextAreaElement | null>(null);
  const roundSeq = useRef(0);
  const aliveRef = useRef(true);

  // The playground's primary reads are the chat catalog and the selectable keys.
  usePageReadback(chatModels === null || availableKeys === null, catalogError ? new Error(catalogError) : keyChoicesError ? new Error(keyChoicesError) : null);

  // 模型选择来自当前范围目录；只读 catalog 响应携带 kind，页面过滤启用且
  // kind=chat 的模型。读取失败保持显式错误与重试，不降级为自由文本输入。
  useEffect(() => {
    let alive = true;
    setCatalogError('');
    c.collection(c.scoped(c.user.platform ? 'catalog?include_ungranted=true' : 'catalog'))
      .then((values: any[]) => {
        if (!alive) return;
        const aliases = values.filter(entry => entry.enabled && entry.kind === 'chat').map(entry => entry.alias as string);
        setChatModels(aliases);
        if (initial?.model) {
          if (aliases.includes(initial.model)) setModel(initial.model);
          else setHandoffHint(`当前目录无此 chat 模型：${initial.model}`);
        }
      })
      .catch(error => {
        if (alive) setCatalogError(error instanceof Error ? error.message : String(error));
      });
    return () => {
      alive = false;
    };
    // 页面按 pageKey 挂载，目录范围在挂载时已固定；catalogNonce 只服务手动重读。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [catalogNonce]);

  useEffect(() => {
    aliveRef.current = true;
    return () => {
      aliveRef.current = false;
      controllerRef.current?.abort();
    };
  }, []);

  const role = c.role();
  const canSelectKey = role === 'administrator' || role === 'developer';
  const tenantActive = c.tenants.find(value => value.id === c.tenant)?.active !== false;

  // 选择来源按需读取当前租户的 Key 列表；手工来源不增加请求。服务端按作用域/
  // 角色裁剪列表，并给出该 Key 当前是否可用与其可调用的 chat 模型，页面只渲染
  // 这些安全标识，不在本地重算生命周期或授权规则。
  useEffect(() => {
    if (source !== 'selected' || !c.tenant || !canSelectKey) return;
    let alive = true;
    setKeyChoicesError('');
    c.collection(c.tenantPath('keys'))
      .then(keysValue => {
        if (!alive) return;
        setAvailableKeys(keysValue as KeyChoice[]);
      })
      .catch(error => {
        if (!alive) return;
        setAvailableKeys(null);
        setKeyChoicesError(error instanceof Error ? error.message : String(error));
      });
    return () => {
      alive = false;
    };
    // tenant is fixed for the mounted page; the nonce serves manual re-reads.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [source, keyChoicesNonce, c.tenant, canSelectKey]);

  const usableKeys = (availableKeys ?? []).filter(choice => choice.usable === true);
  const selectedKey = usableKeys.find(choice => choice.id === selectedKeyId);
  const selectedModels = selectedKey?.chat_models ?? [];
  const modelOptions = source === 'selected' ? selectedModels : chatModels ?? [];

  // 失效 Key 在重新读取后不再可选；清空选择与模型，避免带着不可用状态发送。
  useEffect(() => {
    if (availableKeys !== null && selectedKeyId && !usableKeys.some(choice => choice.id === selectedKeyId)) {
      setSelectedKeyId('');
      setModel('');
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [availableKeys, tenantActive]);

  // 切换来源或 Key 后，当前模型不在新列表就清空，绝不静默替换。
  useEffect(() => {
    if (model && !modelOptions.includes(model)) setModel('');
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [source, selectedKeyId, chatModels, availableKeys]);

  // Shared configuration validation for sending and regenerating. The UI uses
  // the same rules to explain a blocked regenerate button; the handlers check
  // again so a bypassed control can never dispatch an invalid call.
  const basicConfigIssue = (): string => {
    const keyValue = key.trim();
    if (source === 'selected') {
      if (!c.tenant) return '请先选择租户后再选择 Key';
      if (!canSelectKey) return '当前角色只能手工输入 Key';
      if (!selectedKey) return '请先选择可用的 Key';
      if (selectedModels.length === 0) return '该 Key 没有可用的 chat 模型';
    } else if (!keyValue) {
      return '请先输入应用 API Key';
    }
    if (!model) return '请先选择模型';
    if (source === 'selected' && !selectedModels.includes(model)) return '所选 Key 没有该模型的授权，请重新选择';
    return '';
  };

  const paramsConfigIssue = (): string => {
    if (temperature.trim() !== '') {
      const parsed = Number(temperature);
      if (!Number.isFinite(parsed) || parsed < 0 || parsed > 2) return '温度必须是 0–2 之间的数值';
    }
    if (maxTokens.trim() !== '') {
      const parsed = Number(maxTokens);
      if (!Number.isInteger(parsed) || parsed < 1) return '最大输出长度必须是正整数';
    }
    return '';
  };

  const configIssue = basicConfigIssue() || paramsConfigIssue();

  const parseRequestConfig = (): RequestConfig => {
    let temperatureValue: number | undefined;
    if (temperature.trim() !== '') temperatureValue = Number(temperature);
    let maxTokensValue: number | undefined;
    if (maxTokens.trim() !== '') maxTokensValue = Number(maxTokens);
    return {
      usingSelected: source === 'selected',
      keyValue: key.trim(),
      modelValue: model,
      temperatureValue,
      maxTokensValue,
      streamValue: stream,
    };
  };

  const requestHeaders = (config: RequestConfig, keyId: string): Record<string, string> => {
    const headers: Record<string, string> = { 'Content-Type': 'application/json' };
    if (config.usingSelected) {
      // 选择路径只携带 Key ID 与会话材料，绝不携带原 Key。
      headers['X-CSRF-Token'] = c.csrf;
      headers['X-Console-Key-ID'] = keyId;
    } else {
      headers.Authorization = `Bearer ${config.keyValue}`;
    }
    // Every send and every regenerate is a new independent metered call.
    headers['Idempotency-Key'] = crypto.randomUUID();
    return headers;
  };

  const requestBody = (config: RequestConfig, messages: Array<{ role: string; content: string }>): Record<string, unknown> => {
    const body: Record<string, unknown> = { model: config.modelValue, messages, stream: config.streamValue };
    if (config.streamValue) body.stream_options = { include_usage: true };
    if (config.temperatureValue !== undefined) body.temperature = config.temperatureValue;
    if (config.maxTokensValue !== undefined) body.max_tokens = config.maxTokensValue;
    return body;
  };

  const requestUrl = (config: RequestConfig): string => config.usingSelected
    ? `/admin/api/workspace/playground/chat/completions?tenant=${encodeURIComponent(c.tenant)}`
    : '/v1/chat/completions';

  // One shared request executor for initial sends and regenerations: same
  // endpoints, headers, SSE parsing, size caps, error classification and stop
  // handling. Only the caller decides what a completed outcome does.
  const executeRequest = async (options: {
    url: string;
    headers: Record<string, string>;
    body: Record<string, unknown>;
    streamMode: boolean;
    onDelta?: (chunk: string) => void;
  }): Promise<RequestOutcome> => {
    const controller = new AbortController();
    controllerRef.current = controller;
    c.api.track(controller);
    const started = performance.now();
    const finishTime = () => Math.round(performance.now() - started);
    let requestId = '';
    try {
      const init: RequestInit = {
        method: 'POST',
        signal: controller.signal,
        headers: options.headers,
        body: JSON.stringify(options.body),
      };
      // 两个来源都经共享 ApiClient.stream 打开响应；features 不直接 fetch。
      const response = await c.api.stream(options.url, init);
      requestId = response.headers.get('X-Request-ID') ?? '';
      if (!response.ok) {
        // One user action issues one request: read the error body once and
        // classify it, never retrying or re-sending on a parse failure.
        let raw: string;
        try {
          raw = await response.text();
        } catch (readError) {
          if ((readError as Error)?.name === 'AbortError') throw readError;
          const message = readError instanceof Error ? readError.message : String(readError);
          return {
            kind: 'failed',
            requestId,
            usage: null,
            durationMs: finishTime(),
            errorText: `服务返回 HTTP ${response.status}（读取错误响应失败：${message}）`,
            errorHint: '费用可能待确认',
            errorCode: '',
          };
        }
        const failure = classifyFailureBody(response.status, raw, options.headers['X-Console-Key-ID'] !== undefined, requestId);
        // The response header is authoritative; the body is only a fallback.
        if (!requestId) requestId = failure.requestId;
        return {
          kind: 'failed',
          requestId,
          usage: null,
          durationMs: finishTime(),
          errorText: failure.text,
          errorHint: failure.hint,
          errorCode: failure.code,
        };
      }
      if (!options.streamMode) {
        const value = await response.json();
        const usageValue = value.usage ?? null;
        return {
          kind: 'complete',
          assistant: value.choices?.[0]?.message?.content ?? '',
          requestId,
          durationMs: finishTime(),
          usage: usageValue ? { prompt: usageValue.prompt_tokens ?? null, completion: usageValue.completion_tokens ?? null, total: usageValue.total_tokens ?? null } : null,
        };
      }
      const reader = response.body?.getReader();
      if (!reader) throw new Error('响应没有流式内容');
      const decoder = new TextDecoder();
      let buffer = '';
      let done = false;
      let usage: RoundUsage | null = null;
      let assistant = '';
      let failureText = '';
      let failureHint = '';
      let textLength = 0;
      for (;;) {
        const result = await reader.read();
        if (result.done) break;
        buffer += decoder.decode(result.value, { stream: true });
        buffer = buffer.replace(/\r\n/g, '\n');
        if (buffer.length > 1048576) {
          failureText = '流帧超过安全上限';
          failureHint = '费用可能待确认';
          break;
        }
        for (;;) {
          const boundary = buffer.indexOf('\n\n');
          if (boundary < 0 || failureText) break;
          const frame = buffer.slice(0, boundary);
          buffer = buffer.slice(boundary + 2);
          let data = '';
          for (const line of frame.split('\n')) {
            if (line.startsWith('data:')) data += (data ? '\n' : '') + line.slice(5).trim();
          }
          if (!data) continue;
          if (data === '[DONE]') {
            done = true;
            break;
          }
          const value = JSON.parse(data);
          if (value.error) {
            // The 200 response already began streaming, so this is a real
            // interruption, not an inbound admission rejection: keep the
            // dictionary reason but never claim the upstream was untouched or
            // that no fee can apply.
            failureText = errorMessage(value.error.code ?? 'stream_interrupted');
            failureHint = '流已开始，费用可能待确认；本页不会自动重试。';
            break;
          }
          const delta = value.choices?.[0]?.delta?.content;
          if (delta) {
            const chunk = String(delta);
            textLength += chunk.length;
            assistant += chunk;
            options.onDelta?.(chunk);
            if (textLength > 1048576) {
              failureText = '输出超过本地展示上限';
              failureHint = '费用可能待确认';
              break;
            }
          }
          if (value.usage) {
            usage = { prompt: value.usage.prompt_tokens ?? null, completion: value.usage.completion_tokens ?? null, total: value.usage.total_tokens ?? null };
          }
        }
        if (done || failureText) break;
      }
      if (failureText) {
        return { kind: 'failed', requestId, usage, durationMs: finishTime(), errorText: failureText, errorHint: failureHint, errorCode: '' };
      }
      if (!done) {
        return {
          kind: 'failed',
          requestId,
          usage,
          durationMs: finishTime(),
          errorText: errorMessage('stream_interrupted'),
          errorHint: '流未收到正常结束标记，费用可能待确认',
          errorCode: '',
        };
      }
      c.notice('本地接收结束；真实计量与多尝试请查看同ID记录。');
      return { kind: 'complete', assistant, requestId, usage, durationMs: finishTime() };
    } catch (error) {
      // 浏览器与测试桩都可能以 DOMException 或普通 Error 形态给出 AbortError，
      // 按名称统一识别为停止；其余按失败呈现。
      if ((error as Error)?.name === 'AbortError') {
        return { kind: 'stopped', requestId, durationMs: finishTime() };
      }
      return {
        kind: 'failed',
        requestId,
        usage: null,
        durationMs: finishTime(),
        errorText: error instanceof Error ? error.message : String(error),
        errorHint: '费用可能待确认',
        errorCode: '',
      };
    } finally {
      c.api.untrack(controller);
      controllerRef.current = null;
    }
  };

  const updateAttempt = (id: number, update: (attempt: Attempt | null) => Attempt | null) => {
    setRounds(current => current.map(round => (round.id === id ? { ...round, attempt: update(round.attempt) } : round)));
  };

  const send = async (content: string) => {
    if (busyRef.current) return;
    const basic = basicConfigIssue();
    if (basic) return setFormError(basic);
    const text = content.trim();
    if (!text) return setFormError('请输入消息');
    const params = paramsConfigIssue();
    if (params) return setFormError(params);
    const config = parseRequestConfig();
    setFormError('');
    busyRef.current = true;
    setBusy(true);
    const roundId = ++roundSeq.current;
    const systemPrompt = system.trim();
    setRounds(current => [...current, {
      id: roundId,
      user: text,
      systemPrompt,
      versions: [],
      selected: 0,
      attempt: {
        kind: 'initial',
        status: 'pending',
        partial: '',
        requestId: '',
        usage: null,
        durationMs: null,
        errorText: '',
        errorHint: '',
        errorCode: '',
      },
    }]);
    setMessage('');
    // 上下文只取完成轮：有完整版本的轮次使用当前所选版本，无版本的停止/失败轮
    // 整轮排除，避免悬空或伪装的成功轮。
    const history = rounds.flatMap(round => {
      const version = selectedVersion(round);
      if (!version) return [];
      return [
        { role: 'user', content: round.user },
        { role: 'assistant', content: version.assistant },
      ];
    });
    const messages = [
      ...(systemPrompt ? [{ role: 'system', content: systemPrompt }] : []),
      ...history,
      { role: 'user', content: text },
    ];
    const body = requestBody(config, messages);
    const headers = requestHeaders(config, selectedKeyId);
    try {
      const outcome = await executeRequest({
        url: requestUrl(config),
        headers,
        body,
        streamMode: config.streamValue,
        onDelta: chunk => {
          if (!aliveRef.current) return;
          updateAttempt(roundId, attempt => (attempt ? { ...attempt, partial: attempt.partial + chunk } : attempt));
        },
      });
      if (!aliveRef.current) return;
      if (outcome.kind === 'complete') {
        setRounds(current => current.map(round => (round.id === roundId ? {
          ...round,
          versions: [{ assistant: outcome.assistant, requestId: outcome.requestId, usage: outcome.usage, durationMs: outcome.durationMs }],
          selected: 0,
          attempt: null,
        } : round)));
      } else if (outcome.kind === 'failed') {
        updateAttempt(roundId, attempt => ({
          kind: 'initial',
          status: 'failed',
          partial: attempt?.partial ?? '',
          requestId: outcome.requestId,
          usage: outcome.usage,
          durationMs: outcome.durationMs,
          errorText: outcome.errorText,
          errorHint: outcome.errorHint,
          errorCode: outcome.errorCode,
        }));
      } else {
        updateAttempt(roundId, attempt => ({
          kind: 'initial',
          status: 'stopped',
          partial: attempt?.partial ?? '',
          requestId: outcome.requestId,
          usage: null,
          durationMs: outcome.durationMs,
          errorText: '',
          errorHint: '',
          errorCode: '',
        }));
      }
    } finally {
      busyRef.current = false;
      if (aliveRef.current) setBusy(false);
    }
  };

  const regenerate = async () => {
    if (busyRef.current) return;
    const target = rounds[rounds.length - 1];
    if (!target || target.versions.length === 0) return;
    const basic = basicConfigIssue();
    if (basic) return setFormError(basic);
    const params = paramsConfigIssue();
    if (params) return setFormError(params);
    const config = parseRequestConfig();
    setFormError('');
    busyRef.current = true;
    setBusy(true);
    let keyIdForRequest = selectedKeyId;
    try {
      if (config.usingSelected) {
        // Re-read the tenant key list before regenerating: a revoked key or a
        // withdrawn model grant must block locally instead of being dispatched.
        let keysValue: KeyChoice[];
        try {
          keysValue = await c.collection(c.tenantPath('keys')) as KeyChoice[];
        } catch (error) {
          if (!aliveRef.current) return;
          setAvailableKeys(null);
          setKeyChoicesError(error instanceof Error ? error.message : String(error));
          setFormError(`重新生成前读取 Key 失败：${error instanceof Error ? error.message : String(error)}`);
          return;
        }
        if (!aliveRef.current) return;
        setAvailableKeys(keysValue);
        setKeyChoicesError('');
        const freshUsable = keysValue.filter(choice => choice.usable === true);
        const freshKey = freshUsable.find(choice => choice.id === selectedKeyId);
        if (!freshKey) {
          setSelectedKeyId('');
          setModel('');
          setFormError('所选 Key 已不可用，请重新选择');
          return;
        }
        const freshModels = freshKey.chat_models ?? [];
        if (!freshModels.includes(config.modelValue)) {
          setModel('');
          setFormError('所选 Key 没有该模型的授权，请重新选择');
          return;
        }
        keyIdForRequest = freshKey.id;
      }
      // The regenerate attempt keeps every existing version; only a complete
      // success appends a new one and selects it.
      setRounds(current => current.map(round => (round.id === target.id ? {
        ...round,
        attempt: {
          kind: 'regenerate',
          status: 'pending',
          partial: '',
          requestId: '',
          usage: null,
          durationMs: null,
          errorText: '',
          errorHint: '',
          errorCode: '',
        },
      } : round)));
      const history = rounds.slice(0, -1).flatMap(round => {
        const version = selectedVersion(round);
        if (!version) return [];
        return [
          { role: 'user', content: round.user },
          { role: 'assistant', content: version.assistant },
        ];
      });
      const messages = [
        ...(target.systemPrompt ? [{ role: 'system', content: target.systemPrompt }] : []),
        ...history,
        { role: 'user', content: target.user },
      ];
      const body = requestBody(config, messages);
      const headers = requestHeaders(config, keyIdForRequest);
      const outcome = await executeRequest({
        url: requestUrl(config),
        headers,
        body,
        streamMode: config.streamValue,
      });
      if (!aliveRef.current) return;
      if (outcome.kind === 'complete') {
        setRounds(current => current.map(round => {
          if (round.id !== target.id) return round;
          const versions = [...round.versions, {
            assistant: outcome.assistant,
            requestId: outcome.requestId,
            usage: outcome.usage,
            durationMs: outcome.durationMs,
          }];
          return { ...round, versions, selected: versions.length - 1, attempt: null };
        }));
      } else if (outcome.kind === 'failed') {
        updateAttempt(target.id, () => ({
          kind: 'regenerate',
          status: 'failed',
          partial: '',
          requestId: outcome.requestId,
          usage: outcome.usage,
          durationMs: outcome.durationMs,
          errorText: outcome.errorText,
          errorHint: outcome.errorHint,
          errorCode: outcome.errorCode,
        }));
      } else {
        updateAttempt(target.id, () => ({
          kind: 'regenerate',
          status: 'stopped',
          partial: '',
          requestId: outcome.requestId,
          usage: null,
          durationMs: outcome.durationMs,
          errorText: '',
          errorHint: '',
          errorCode: '',
        }));
      }
    } finally {
      busyRef.current = false;
      if (aliveRef.current) setBusy(false);
    }
  };

  const resend = () => {
    const last = rounds[rounds.length - 1];
    if (!last || roundStatus(last) === 'complete') return;
    void send(last.user);
  };

  const selectVersion = (roundId: number, index: number) => {
    if (busyRef.current) return;
    setRounds(current => current.map(round => (
      round.id === roundId && index >= 0 && index < round.versions.length ? { ...round, selected: index } : round
    )));
  };

  // The detail button follows the newest round's currently selected version;
  // an initial failed/stopped round with no version falls back to its attempt.
  // Falling back to an older round's id would open the previous request's log
  // when the latest attempt failed without an X-Request-ID.
  const latestRound = rounds[rounds.length - 1];
  const latestRequestId = latestRound ? roundRequestId(latestRound) : '';
  const latestRoundSettled = latestRound !== undefined && roundStatus(latestRound) !== 'pending';
  const lastRoundHasVersions = latestRound !== undefined && latestRound.versions.length > 0;
  const regenerating = lastRoundHasVersions && latestRound.attempt?.kind === 'regenerate' && latestRound.attempt.status === 'pending';
  const sourceSummary =
    source === 'manual'
      ? '本次调用来源：手工输入的应用 API Key'
      : `本次调用来源：${selectedKey ? `已选 Key「${selectedKey.name ?? selectedKey.id} · ${selectedKey.hint ?? ''}」` : '选择已有 Key'}`;

  // 导出使用点击瞬间的 rounds 快照，不读写发送状态、会话配置或后续流式增量。
  // 有完整版本的轮次只导出当前所选版本；无版本的初始轮沿用既有片段与状态。
  // 失败只提示并保留会话，用户可以继续对话并再次导出。
  const exportMarkdown = () => {
    c.notice('');
    if (rounds.length === 0) {
      c.notice('当前会话没有可导出的对话');
      return;
    }
    const exportable = rounds.map(round => {
      const version = selectedVersion(round);
      if (version) {
        return { user: round.user, assistant: version.assistant, status: 'complete' as const, errorText: '', errorHint: '' };
      }
      const attempt = round.attempt;
      return {
        user: round.user,
        assistant: attempt?.partial ?? '',
        status: (attempt?.status ?? 'pending') as RoundStatus,
        errorText: attempt?.errorText ?? '',
        errorHint: attempt?.errorHint ?? '',
      };
    });
    try {
      savePlaygroundMarkdown(exportable, playgroundMarkdownFilename(new Date()));
    } catch {
      c.notice('导出失败，请重试');
    }
  };

  return (
    <section>
      <form
        id="call-form"
        className="card"
        onSubmit={event => {
          event.preventDefault();
          void send(message);
        }}
      >
        <fieldset className="choice-picker" role="radiogroup" aria-label="调用来源">
          <legend>调用来源</legend>
          <label className="choice-option">
            <input type="radio" name="call-source" value="manual" checked={source === 'manual'} onChange={() => setSource('manual')} />
            手工输入 Key
          </label>
          <label className="choice-option">
            <input type="radio" name="call-source" value="selected" checked={source === 'selected'} disabled={!canSelectKey} onChange={() => setSource('selected')} />
            选择已有 Key
          </label>
        </fieldset>
        <small id="call-source-summary">{sourceSummary}</small>
        {!canSelectKey ? <small>当前角色只能手工输入 Key。</small> : null}
        <label htmlFor="call-key">应用API Key（不会保存）</label>
        <input
          id="call-key"
          type="password"
          className="secret"
          autoComplete="off"
          disabled={source === 'selected'}
          value={key}
          onChange={event => setKey(event.target.value)}
        />
        <label htmlFor="call-key-select">已有 Key</label>
        <select
          id="call-key-select"
          disabled={source !== 'selected' || !c.tenant || !canSelectKey}
          value={selectedKeyId}
          onChange={event => setSelectedKeyId(event.target.value)}
        >
          <option value="">
            {source !== 'selected'
              ? '仅在「选择已有 Key」时可用'
              : !canSelectKey
                ? '当前角色只能手工输入 Key'
                : !c.tenant
                  ? '请先选择租户'
                  : keyChoicesError
                    ? '读取失败，请重试'
                    : availableKeys === null
                      ? '正在读取 Key…'
                      : '请选择 Key'}
          </option>
          {source === 'selected'
            ? usableKeys.map(choice => {
                const count = choice.chat_models?.length ?? 0;
                return (
                  <option key={choice.id} value={choice.id} disabled={count === 0}>
                    {`${choice.name ?? choice.id} · ${choice.application ?? ''} · ${choice.hint ?? ''} · ${count === 0 ? '无可用 chat 模型' : `${count} 个可用 chat 模型`}`}
                  </option>
                );
              })
            : null}
        </select>
        <label htmlFor="call-model">公共模型名</label>
        <select id="call-model" required value={model} onChange={event => setModel(event.target.value)}>
          {source === 'selected' ? (
            <>
              <option value="">{!selectedKey ? '请先选择 Key' : selectedModels.length === 0 ? '该 Key 没有可用的 chat 模型' : '请选择模型'}</option>
              {selectedModels.map(alias => (
                <option key={alias} value={alias}>{alias}</option>
              ))}
            </>
          ) : chatModels === null ? (
            catalogError ? <option value="">目录读取失败</option> : <option value="">正在读取模型目录…</option>
          ) : (
            <>
              <option value="">请选择模型</option>
              {chatModels.map(alias => (
                <option key={alias} value={alias}>{alias}</option>
              ))}
            </>
          )}
        </select>
        <small>
          {source === 'selected'
            ? keyChoicesError
              ? `读取 Key 与模型失败：${keyChoicesError}`
              : !c.tenant
                ? '请先选择租户后再选择 Key。'
                : !canSelectKey
                  ? '当前角色只能手工输入 Key。'
                  : !tenantActive
                    ? '当前租户已暂停，无法发起调用。'
                    : selectedKey
                      ? `该 Key 可用 chat 模型：${selectedModels.length ? selectedModels.join('、') : '无'}`
                      : '选择 Key 后仅列出其已授权的 chat 模型。'
            : catalogError
              ? `读取模型目录失败：${catalogError}`
              : handoffHint || '仅显示当前范围目录中启用的 chat 模型。'}
        </small>
        {source === 'selected' && c.tenant && canSelectKey ? (
          <button type="button" onClick={() => setKeyChoicesNonce(value => value + 1)}>重新读取 Key 与模型</button>
        ) : null}
        {source !== 'selected' && catalogError ? <button type="button" onClick={() => setCatalogNonce(value => value + 1)}>重新读取目录</button> : null}
        <label htmlFor="call-system">系统提示词（可留空）</label>
        <textarea
          id="call-system"
          data-sensitive="true"
          aria-describedby="call-system-count"
          value={system}
          onChange={event => setSystem(event.target.value)}
        />
        <small id="call-system-count">系统提示词字符数：{characterCount(system)}</small>
        <label htmlFor="call-message">消息</label>
        <textarea
          id="call-message"
          ref={messageRef}
          data-sensitive="true"
          required
          aria-describedby="call-message-count"
          value={message}
          onChange={event => setMessage(event.target.value)}
        />
        <div className="call-message-meta">
          <small id="call-message-count">消息字符数：{characterCount(message)}</small>
          <button
            type="button"
            aria-controls="call-message"
            disabled={message === ''}
            onClick={() => {
              setMessage('');
              messageRef.current?.focus();
            }}
          >
            清空消息
          </button>
        </div>
        <label htmlFor="call-temperature">温度（0–2，可留空）</label>
        <input id="call-temperature" type="text" autoComplete="off" value={temperature} onChange={event => setTemperature(event.target.value)} />
        <label htmlFor="call-max-tokens">最大输出长度（正整数，可留空）</label>
        <input id="call-max-tokens" type="text" autoComplete="off" value={maxTokens} onChange={event => setMaxTokens(event.target.value)} />
        <label htmlFor="call-stream">SSE流式</label>
        <input id="call-stream" type="checkbox" checked={stream} onChange={event => setStream(event.target.checked)} />
        {formError ? <div className="error">{formError}</div> : null}
        <div className="actions">
          <button type="submit" className="primary" disabled={busy}>发送</button>
          <button type="button" disabled={!busy} onClick={() => controllerRef.current?.abort()}>停止本地接收（费用可能待确认）</button>
          <button type="button" disabled={busy || rounds.length === 0 || roundStatus(rounds[rounds.length - 1]) === 'complete'} onClick={resend}>重发最后一轮</button>
          {lastRoundHasVersions ? (
            <button
              type="button"
              aria-describedby="call-regenerate-hint"
              disabled={busy || configIssue !== '' || regenerating}
              onClick={() => { void regenerate(); }}
            >
              {regenerating ? '正在重新生成…' : '重新生成最后一轮'}
            </button>
          ) : null}
          <button type="button" disabled={busy || rounds.length === 0} onClick={() => { setRounds([]); setFormError(''); }}>清空对话</button>
          <button type="button" id="call-export" onClick={exportMarkdown}>导出 Markdown</button>
        </div>
        {lastRoundHasVersions ? (
          <div className="call-regenerate">
            <small id="call-regenerate-hint">重新生成会发起新的独立调用并按实际请求计量；不会自动重试。</small>
            {configIssue ? <small className="call-regenerate-blocked">{`无法重新生成：${configIssue}`}</small> : null}
          </div>
        ) : null}
        <div id="call-output">
          {rounds.length === 0 ? '尚未调用' : rounds.map((round, index) => {
            const status = roundStatus(round);
            const version = selectedVersion(round);
            const attempt = round.attempt;
            const locked = index < rounds.length - 1;
            const assistant = version ? version.assistant : attempt?.partial ?? '';
            const pending = status === 'pending';
            return (
              <div key={round.id} className="round" data-round-id={round.id} data-status={status} data-request-id={roundRequestId(round)}>
                <small>用户</small>
                <pre>{round.user}</pre>
                <small>模型</small>
                <pre>{pending && !assistant ? '正在调用…' : assistant || '（无文本输出）'}</pre>
                {round.versions.length > 0 ? (
                  <div className="round-versions">
                    <small className="round-version-label">{`第 ${round.selected + 1} 版 / 共 ${round.versions.length} 版${locked ? '（已固定）' : ''}`}</small>
                    {!locked && round.versions.length > 1 ? (
                      <>
                        <button type="button" disabled={busy || round.selected === 0} onClick={() => selectVersion(round.id, round.selected - 1)}>上一版</button>
                        <button type="button" disabled={busy || round.selected === round.versions.length - 1} onClick={() => selectVersion(round.id, round.selected + 1)}>下一版</button>
                      </>
                    ) : null}
                  </div>
                ) : null}
                <small>{roundMeta(round)}</small>
                {version && attempt && attempt.kind === 'regenerate' ? (
                  attempt.status === 'pending' ? (
                    <small className="round-regenerate-status">正在重新生成…完整成功前不会替换当前版本。</small>
                  ) : attempt.status === 'failed' ? (
                    <div className="error round-regenerate-error">
                      {`重新生成失败：${attempt.errorText}`}
                      {attempt.errorCode ? <small>{`错误码：${attempt.errorCode}`}</small> : null}
                      <small>{`Request ID：${attempt.requestId || '未知'}`}</small>
                      {attempt.errorHint ? <small>{` ${attempt.errorHint}`}</small> : null}
                    </div>
                  ) : (
                    <small className="round-regenerate-status">已停止重新生成；原版本保留；费用可能待确认；不自动重试。</small>
                  )
                ) : null}
                {!version && status === 'failed' ? (
                  <div className="error">
                    {`调用失败：${attempt?.errorText ?? ''}`}
                    {attempt?.errorCode ? <small>{`错误码：${attempt.errorCode}`}</small> : null}
                    <small>{`Request ID：${attempt?.requestId || '未知'}`}</small>
                    {attempt?.errorHint ? <small>{` ${attempt.errorHint}`}</small> : null}
                  </div>
                ) : null}
                {!version && status === 'stopped' ? <small>已停止本地接收；费用可能待确认。该轮不进入后续上下文，可重发。</small> : null}
              </div>
            );
          })}
        </div>
        <button type="button" disabled={!latestRequestId} onClick={() => { requestDetail(c, latestRequestId).catch(error => c.notice(error instanceof Error ? error.message : String(error))); }}>查看同Request ID日志</button>
        {latestRoundSettled && !latestRequestId ? <small>本轮没有可用的 Request ID，暂时无法打开同 ID 记录。</small> : null}
      </form>
    </section>
  );
}
