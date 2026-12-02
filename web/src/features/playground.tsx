import { useEffect, useRef, useState } from 'react';
import { useConsole } from '../shared/context';
import { errorMessage } from '../shared/errors';
import { requestDetail } from './editors';
import { playgroundMarkdownFilename, savePlaygroundMarkdown } from './playground-export';

// 会话内 Key 与对话轮只存在于本页面组件状态：外壳以 pageKey 挂载页面，切页、
// 换租户、刷新或退出都会卸载本组件，Key 与对话随之清空；不写入任何浏览器存储，
// 服务端也没有聊天历史。每次发送都是一次普通网关调用（独立请求 ID、独立计量）。
interface RoundUsage {
  prompt: number | null;
  completion: number | null;
  total: number | null;
}

interface Round {
  id: number;
  user: string;
  assistant: string;
  status: 'pending' | 'complete' | 'stopped' | 'failed';
  requestId: string;
  usage: RoundUsage | null;
  durationMs: number | null;
  errorText: string;
  errorHint: string;
}

// gatewayFailure maps a gateway rejection to a readable reason plus a
// correction hint. The 401 stays a playground-local message: the shared
// dictionary keeps its management-session meaning for the rest of the console.
function gatewayFailure(status: number, code: string): { text: string; hint: string } {
  if (status === 401 && code === 'unauthorized') {
    return { text: '应用API Key 无效或已停用，请检查后重试', hint: '请就地修改 Key 后重发；已完成的对话会保留。' };
  }
  if (status === 403) {
    return { text: errorMessage(code), hint: '请改用已授权模型，或联系管理员调整授权。' };
  }
  if (status === 429 && (code.startsWith('tenant_') || code.startsWith('key_'))) {
    return { text: errorMessage(code), hint: '请等待限额窗口后重发、调整限额或更换 Key。' };
  }
  return { text: errorMessage(code), hint: '' };
}

// roundMeta renders one contiguous line so request ID、耗时与用量在界面与
// 旅程断言中都保持单段文本；用量未知不伪造数字（unknown_is_not_zero）。
function roundMeta(round: Round): string {
  const usage = round.usage
    ? ` · 用量 输入 ${round.usage.prompt ?? '未知'} · 输出 ${round.usage.completion ?? '未知'} · 共 ${round.usage.total ?? '未知'} tokens`
    : ' · 用量未知';
  return `请求 ${round.requestId || '未知'} · 耗时 ${round.durationMs === null ? '未知' : `${round.durationMs} ms`}${usage}`;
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
  const busyRef = useRef(false);
  const controllerRef = useRef<AbortController | null>(null);
  const roundSeq = useRef(0);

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
    return () => {
      controllerRef.current?.abort();
    };
  }, []);

  const patchRound = (id: number, patch: Partial<Round>) => {
    setRounds(current => current.map(round => (round.id === id ? { ...round, ...patch } : round)));
  };
  const appendAssistant = (id: number, delta: string) => {
    setRounds(current => current.map(round => (round.id === id ? { ...round, assistant: round.assistant + delta } : round)));
  };

  const send = async (content: string) => {
    if (busyRef.current) return;
    const keyValue = key.trim();
    const modelValue = model;
    const text = content.trim();
    setFormError('');
    // 本地校验不满足时不发起网关调用，也就不产生调用记录。
    if (!keyValue) return setFormError('请先输入应用 API Key');
    if (!modelValue) return setFormError('请先选择模型');
    if (!text) return setFormError('请输入消息');
    let temperatureValue: number | undefined;
    if (temperature.trim() !== '') {
      const parsed = Number(temperature);
      if (!Number.isFinite(parsed) || parsed < 0 || parsed > 2) return setFormError('温度必须是 0–2 之间的数值');
      temperatureValue = parsed;
    }
    let maxTokensValue: number | undefined;
    if (maxTokens.trim() !== '') {
      const parsed = Number(maxTokens);
      if (!Number.isInteger(parsed) || parsed < 1) return setFormError('最大输出长度必须是正整数');
      maxTokensValue = parsed;
    }
    busyRef.current = true;
    setBusy(true);
    const roundId = ++roundSeq.current;
    setRounds(current => [...current, { id: roundId, user: text, assistant: '', status: 'pending', requestId: '', usage: null, durationMs: null, errorText: '', errorHint: '' }]);
    setMessage('');
    // 上下文只取完成轮：停止/失败/中断轮整轮排除，避免悬空或伪装的成功轮。
    const history = rounds.filter(round => round.status === 'complete').flatMap(round => [
      { role: 'user', content: round.user },
      { role: 'assistant', content: round.assistant },
    ]);
    const messages = [
      ...(system.trim() ? [{ role: 'system', content: system.trim() }] : []),
      ...history,
      { role: 'user', content: text },
    ];
    const body: Record<string, unknown> = { model: modelValue, messages, stream };
    if (stream) body.stream_options = { include_usage: true };
    if (temperatureValue !== undefined) body.temperature = temperatureValue;
    if (maxTokensValue !== undefined) body.max_tokens = maxTokensValue;
    const controller = new AbortController();
    controllerRef.current = controller;
    c.api.track(controller);
    const started = performance.now();
    const finishTime = () => Math.round(performance.now() - started);
    let requestId = '';
    try {
      const response = await fetch('/v1/chat/completions', {
        method: 'POST',
        signal: controller.signal,
        headers: {
          'Content-Type': 'application/json',
          Authorization: `Bearer ${keyValue}`,
          'Idempotency-Key': crypto.randomUUID(),
        },
        body: JSON.stringify(body),
      });
      requestId = response.headers.get('X-Request-ID') ?? '';
      if (!response.ok) {
        let code = 'invalid_request';
        try {
          const value = await response.json();
          code = value.error?.code ?? code;
        } catch {
          // keep the generic code
        }
        const failure = gatewayFailure(response.status, code);
        patchRound(roundId, { status: 'failed', requestId, durationMs: finishTime(), errorText: failure.text, errorHint: failure.hint });
        return;
      }
      if (!stream) {
        const value = await response.json();
        const usageValue = value.usage ?? null;
        patchRound(roundId, {
          status: 'complete',
          requestId,
          durationMs: finishTime(),
          assistant: value.choices?.[0]?.message?.content ?? '',
          usage: usageValue ? { prompt: usageValue.prompt_tokens ?? null, completion: usageValue.completion_tokens ?? null, total: usageValue.total_tokens ?? null } : null,
        });
      } else {
        const reader = response.body?.getReader();
        if (!reader) throw new Error('响应没有流式内容');
        const decoder = new TextDecoder();
        let buffer = '';
        let done = false;
        let usage: RoundUsage | null = null;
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
              failureText = errorMessage(value.error.code ?? 'stream_interrupted');
              failureHint = '费用可能待确认';
              break;
            }
            const delta = value.choices?.[0]?.delta?.content;
            if (delta) {
              const chunk = String(delta);
              textLength += chunk.length;
              appendAssistant(roundId, chunk);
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
          patchRound(roundId, { status: 'failed', requestId, usage, durationMs: finishTime(), errorText: failureText, errorHint: failureHint });
        } else if (!done) {
          patchRound(roundId, { status: 'failed', requestId, usage, durationMs: finishTime(), errorText: errorMessage('stream_interrupted'), errorHint: '流未收到正常结束标记，费用可能待确认' });
        } else {
          patchRound(roundId, { status: 'complete', requestId, usage, durationMs: finishTime() });
          c.notice('本地接收结束；真实计量与多尝试请查看同ID记录。');
        }
      }
    } catch (error) {
      // 浏览器与测试桩都可能以 DOMException 或普通 Error 形态给出 AbortError，
      // 按名称统一识别为停止；其余按失败呈现。
      if ((error as Error)?.name === 'AbortError') {
        patchRound(roundId, { status: 'stopped', requestId, durationMs: finishTime() });
      } else {
        patchRound(roundId, { status: 'failed', requestId, durationMs: finishTime(), errorText: error instanceof Error ? error.message : String(error), errorHint: '费用可能待确认' });
      }
    } finally {
      c.api.untrack(controller);
      controllerRef.current = null;
      busyRef.current = false;
      setBusy(false);
    }
  };

  const resend = () => {
    const last = rounds[rounds.length - 1];
    if (!last || last.status === 'complete') return;
    void send(last.user);
  };

  const latestRequestId = rounds.reduce((id, round) => round.requestId || id, '');

  // 导出使用点击瞬间的 rounds 快照，不读写发送状态、会话配置或后续流式增量。
  // 失败只提示并保留会话，用户可以继续对话并再次导出。
  const exportMarkdown = () => {
    c.notice('');
    if (rounds.length === 0) {
      c.notice('当前会话没有可导出的对话');
      return;
    }
    try {
      savePlaygroundMarkdown(rounds, playgroundMarkdownFilename(new Date()));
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
        <label htmlFor="call-key">应用API Key（不会保存）</label>
        <input id="call-key" type="password" className="secret" autoComplete="off" required value={key} onChange={event => setKey(event.target.value)} />
        <label htmlFor="call-model">公共模型名</label>
        <select id="call-model" required value={model} onChange={event => setModel(event.target.value)}>
          {chatModels === null ? (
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
        <small>{catalogError ? `读取模型目录失败：${catalogError}` : handoffHint || '仅显示当前范围目录中启用的 chat 模型。'}</small>
        {catalogError ? <button type="button" onClick={() => setCatalogNonce(value => value + 1)}>重新读取目录</button> : null}
        <label htmlFor="call-system">系统提示词（可留空）</label>
        <textarea id="call-system" data-sensitive="true" value={system} onChange={event => setSystem(event.target.value)} />
        <label htmlFor="call-message">消息</label>
        <textarea id="call-message" data-sensitive="true" required value={message} onChange={event => setMessage(event.target.value)} />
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
          <button type="button" disabled={busy || rounds.length === 0 || rounds[rounds.length - 1].status === 'complete'} onClick={resend}>重发最后一轮</button>
          <button type="button" disabled={busy || rounds.length === 0} onClick={() => { setRounds([]); setFormError(''); }}>清空对话</button>
          <button type="button" id="call-export" onClick={exportMarkdown}>导出 Markdown</button>
        </div>
        <div id="call-output">
          {rounds.length === 0 ? '尚未调用' : rounds.map(round => (
            <div key={round.id} className="round" data-round-id={round.id} data-status={round.status} data-request-id={round.requestId}>
              <small>用户</small>
              <pre>{round.user}</pre>
              <small>模型</small>
              <pre>{round.status === 'pending' && !round.assistant ? '正在调用…' : round.assistant || '（无文本输出）'}</pre>
              <small>{roundMeta(round)}</small>
              {round.status === 'failed' ? (
                <div className="error">
                  {`调用失败：${round.errorText}`}
                  {round.errorHint ? <small>{` ${round.errorHint}`}</small> : null}
                </div>
              ) : null}
              {round.status === 'stopped' ? <small>已停止本地接收；费用可能待确认。该轮不进入后续上下文，可重发。</small> : null}
            </div>
          ))}
        </div>
        <button type="button" disabled={!latestRequestId} onClick={() => { requestDetail(c, latestRequestId).catch(error => c.notice(error instanceof Error ? error.message : String(error))); }}>查看同Request ID日志</button>
      </form>
    </section>
  );
}
