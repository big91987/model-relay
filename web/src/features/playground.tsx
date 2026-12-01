import { useEffect, useRef, useState } from 'react';
import { useConsole } from '../shared/context';
import { errorMessage } from '../shared/errors';
import { requestDetail } from './editors';

export function PlaygroundPage() {
  const c = useConsole();
  const [initial] = useState(() => c.consumeHandoff());
  const [key, setKey] = useState(initial?.key ?? '');
  const [model, setModel] = useState(initial?.model ?? '');
  const [message, setMessage] = useState('');
  const [stream, setStream] = useState(false);
  const [output, setOutput] = useState('尚未调用');
  const [requestId, setRequestId] = useState('');
  const [busy, setBusy] = useState(false);
  const busyRef = useRef(false);
  const controllerRef = useRef<AbortController | null>(null);
  useEffect(() => {
    return () => {
      controllerRef.current?.abort();
    };
  }, []);

  const call = async () => {
    if (busyRef.current) return;
    busyRef.current = true;
    setBusy(true);
    setRequestId('');
    setOutput('正在调用…');
    const controller = new AbortController();
    controllerRef.current = controller;
    c.api.track(controller);
    let id = '';
    try {
      const response = await fetch('/v1/chat/completions', {
        method: 'POST',
        signal: controller.signal,
        headers: {
          'Content-Type': 'application/json',
          Authorization: `Bearer ${key}`,
          'Idempotency-Key': crypto.randomUUID(),
        },
        body: JSON.stringify({
          model,
          messages: [{ role: 'user', content: message }],
          stream,
          ...(stream ? { stream_options: { include_usage: true } } : {}),
        }),
      });
      id = response.headers.get('X-Request-ID') ?? '';
      setRequestId(id);
      if (!response.ok) {
        let code = '无效请求';
        try {
          const value = await response.json();
          code = value.error?.code ?? code;
        } catch {
          // keep the generic code
        }
        throw new Error(errorMessage(code));
      }
      if (!stream) {
        const value = await response.json();
        setOutput(value.choices?.[0]?.message?.content ?? '响应中没有文本');
      } else {
        const reader = response.body?.getReader();
        if (!reader) throw new Error('响应没有流式内容');
        const decoder = new TextDecoder();
        let buffer = '';
        let done = false;
        let text = '';
        for (;;) {
          const result = await reader.read();
          if (result.done) break;
          buffer += decoder.decode(result.value, { stream: true });
          buffer = buffer.replace(/\r\n/g, '\n');
          if (buffer.length > 1048576) throw new Error('流帧超过安全上限');
          let boundary = buffer.indexOf('\n\n');
          while (boundary >= 0) {
            const frame = buffer.slice(0, boundary);
            buffer = buffer.slice(boundary + 2);
            for (const line of frame.split('\n')) {
              if (!line.startsWith('data:')) continue;
              const data = line.slice(5).trim();
              if (data === '[DONE]') {
                done = true;
                continue;
              }
              const value = JSON.parse(data);
              if (value.error) throw new Error(errorMessage(value.error.code ?? 'stream_interrupted'));
              const delta = value.choices?.[0]?.delta?.content;
              if (delta) {
                text += delta;
                if (text.length > 1048576) throw new Error('输出超过本地展示上限');
                setOutput(text);
              }
            }
            boundary = buffer.indexOf('\n\n');
          }
        }
        if (!done) throw new Error('流未正常结束，费用可能待确认');
      }
      c.notice('本地接收结束；真实计量与多尝试请查看同ID记录。');
    } catch (error) {
      if (error instanceof DOMException && error.name === 'AbortError') {
        setOutput(current => `${current === '正在调用…' ? '' : current}\n已停止本地接收；上游用量可能待确认。`);
      } else {
        setOutput(current => `${current === '正在调用…' ? '' : current}\n调用失败：${error instanceof Error ? error.message : String(error)}`);
      }
    } finally {
      c.api.untrack(controller);
      controllerRef.current = null;
      busyRef.current = false;
      setBusy(false);
    }
  };

  return (
    <section>
      <form
        id="call-form"
        className="card"
        onSubmit={event => {
          event.preventDefault();
          void call();
        }}
      >
        <label htmlFor="call-key">应用API Key（不会保存）</label>
        <input id="call-key" type="password" className="secret" autoComplete="off" required value={key} onChange={event => setKey(event.target.value)} />
        <label htmlFor="call-model">公共模型名</label>
        <input id="call-model" type="text" autoComplete="off" required value={model} onChange={event => setModel(event.target.value)} />
        <label htmlFor="call-message">消息</label>
        <textarea id="call-message" data-sensitive="true" required value={message} onChange={event => setMessage(event.target.value)} />
        <label htmlFor="call-stream">SSE流式</label>
        <input id="call-stream" type="checkbox" checked={stream} onChange={event => setStream(event.target.checked)} />
        <div className="actions">
          <button type="submit" className="primary" disabled={busy}>发送</button>
          <button type="button" disabled={!busy} onClick={() => controllerRef.current?.abort()}>停止本地接收（费用可能待确认）</button>
        </div>
        <pre id="call-output">{output}</pre>
        <button type="button" disabled={!requestId} onClick={() => { requestDetail(c, requestId).catch(error => c.notice(error instanceof Error ? error.message : String(error))); }}>查看同Request ID日志</button>
      </form>
    </section>
  );
}
