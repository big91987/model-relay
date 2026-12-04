import { useCallback, useEffect, useRef, useState } from 'react';
import { useConsole } from '../shared/context';
import { list, money } from '../shared/format';

// 后台长文本配音（issue #180）：任务列表与详情抽屉。任务由服务端持久化，
// 离开页面、刷新或服务重启后仍可查；页面只在存在非终态任务时每 10 秒轮询，
// 不展示伪造进度。原文本不落库，因此失败/未知/不可取回只能重新输入后以新
// 操作标识提交。

const POLL_MS = 10000;
const NON_TERMINAL = new Set(['submitting', 'queued', 'running', 'fetching']);

const stateText: Record<string, string> = {
  submitting: '提交中',
  submit_unknown: '提交结果未知（可能已受理、可能产生费用；未自动重试）',
  queued: '已受理/排队中',
  running: '合成中',
  fetching: '结果获取中',
  succeeded: '成功',
  failed: '失败',
  unavailable: '结果无法取回',
};

export function asyncStateText(state: string): string {
  return stateText[state] ?? `未知（${state}）`;
}

function meter(value: any): string {
  if (value === null || value === undefined) return '未知';
  return String(value);
}

function fee(value: any): string {
  if (value === null || value === undefined) return '未知';
  return money(value);
}

export function SpeechAsyncTaskList({ tenant, refreshToken, onLog }: { tenant: string; refreshToken: number; onLog: (id: string) => void }) {
  const c = useConsole();
  const [tasks, setTasks] = useState<any[] | null>(null);
  const [error, setError] = useState('');
  const epoch = useRef(0);

  const load = useCallback(async () => {
    if (!tenant) {
      setTasks([]);
      return;
    }
    const current = ++epoch.current;
    try {
      const value = await c.api.request(c.scoped('speech/async-syntheses?limit=100'));
      if (current !== epoch.current) return;
      setTasks(list(value.data ?? value));
      setError('');
    } catch (loadError) {
      if (current !== epoch.current) return;
      setTasks(current => current ?? []);
      setError(loadError instanceof Error ? loadError.message : String(loadError));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tenant]);

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tenant, refreshToken]);

  useEffect(() => {
    if (!tenant || !tasks || !tasks.some(task => NON_TERMINAL.has(task.state))) return;
    const timer = setInterval(() => void load(), POLL_MS);
    return () => clearInterval(timer);
  }, [tenant, tasks, load]);

  const openDetail = async (id: string) => {
    try {
      const value = await c.api.request(c.scoped(`speech/async-syntheses/${encodeURIComponent(id)}`));
      c.detail(`后台配音任务 · ${id}`, <SpeechAsyncDetail value={value} onLog={onLog} />);
    } catch (detailError) {
      c.notice(detailError instanceof Error ? detailError.message : String(detailError));
    }
  };

  return (
    <div className="card" data-speech-async-tasks>
      <h2>后台配音任务</h2>
      {error ? <div className="error">读取任务失败：{error}</div> : null}
      {tasks === null ? (
        <div>正在读取任务…</div>
      ) : tasks.length === 0 ? (
        <div className="empty" data-speech-async-empty>
          暂无后台配音任务；提交长文本后任务会持久保存在这里。
        </div>
      ) : (
        <div className="table-wrap" tabIndex={0} role="region" aria-label="后台配音任务列表，可横向滚动查看完整列">
          <table>
            <thead>
              <tr>
                <th>创建时间</th>
                <th>模型</th>
                <th>音色</th>
                <th>计数字符</th>
                <th>状态</th>
                <th>费用</th>
                <th>用量</th>
                <th>操作</th>
              </tr>
            </thead>
            <tbody>
              {tasks.map(task => (
                <tr key={task.request_id} data-speech-async-task data-speech-async-task-id={task.request_id} data-speech-async-state={task.state}>
                  <td>{task.created_at}</td>
                  <td>{task.alias}</td>
                  <td>{task.voice_name || task.voice_id}</td>
                  <td>{`${meter(task.text_characters)} / ${meter(task.character_limit)}`}</td>
                  <td data-speech-async-state-text>{asyncStateText(task.state)}</td>
                  <td>{fee(task.fee_micro_usd)}</td>
                  <td>{meter(task.usage_characters)}</td>
                  <td>
                    <button type="button" data-speech-async-detail onClick={() => void openDetail(task.request_id)}>
                      详情
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <small>仅当存在未结束任务时每 10 秒刷新；刷新页面或服务重启后任务仍可恢复。</small>
    </div>
  );
}

export function SpeechAsyncDetail({ value, onLog }: { value: any; onLog: (id: string) => void }) {
  const c = useConsole();
  const [downloadName, setDownloadName] = useState('');
  const id = String(value.request_id);
  const audioReady = value.audio_state === 'ready';
  const audioPath = value.audio_path ?? `speech/async-syntheses/${encodeURIComponent(id)}/audio`;

  const download = async () => {
    try {
      const blob = await c.api.download(c.scoped(`${audioPath}?download=1`));
      const address = URL.createObjectURL(blob);
      const anchor = document.createElement('a');
      anchor.href = address;
      anchor.download = `${value.alias || 'speech'}-${id.slice(0, 8)}.mp3`;
      anchor.click();
      window.setTimeout(() => URL.revokeObjectURL(address), 1000);
      setDownloadName(anchor.download);
    } catch (error) {
      c.notice(error instanceof Error ? error.message : String(error));
    }
  };

  return (
    <div data-speech-async-detail-panel>
      <dl>
        <dt>请求标识</dt><dd>{id}</dd>
        <dt>状态</dt><dd data-speech-async-state={value.state}>{asyncStateText(value.state)}</dd>
        <dt>上游任务标识</dt><dd>{value.provider_task_id || '（提交结果未知或无）'}</dd>
        <dt>模型</dt><dd>{value.alias}</dd>
        <dt>音色</dt><dd>{value.voice_name ? `${value.voice_name}（${value.voice_id}）` : value.voice_id}</dd>
        <dt>计数字符</dt><dd>{`${meter(value.text_characters)} / 上限 ${meter(value.character_limit)}（汉字计 2，其他计 1）`}</dd>
        <dt>参数</dt><dd><code>{value.params}</code></dd>
        <dt>字符用量</dt><dd>{meter(value.usage_characters)}</dd>
        <dt>费用</dt><dd>{fee(value.fee_micro_usd)}（{value.fee_source}）</dd>
        <dt>创建 / 受理</dt><dd>{`${value.created_at} / ${value.submitted_at ?? '—'}`}</dd>
        <dt>开始合成 / 上游完成</dt><dd>{`${value.provider_started_at ?? '—'} / ${value.provider_completed_at ?? '—'}`}</dd>
        <dt>结果取回 / 保留至</dt><dd>{`${value.results_fetched_at ?? '—'} / ${value.retained_until ?? '—'}`}</dd>
        <dt>最近查询异常</dt><dd>{value.last_poll_error || '无'}</dd>
        <dt>失败原因</dt><dd>{value.error_code ? `${value.error_code} ${value.provider_message || ''}`.trim() : '无'}</dd>
      </dl>
      {value.state === 'succeeded' && audioReady ? (
        <div className="speech-detail">
          <audio controls preload="none" src={c.api.url(c.scoped(audioPath))} data-speech-async-audio />
          <div className="actions">
            <button type="button" data-speech-async-download onClick={() => void download()}>下载 MP3</button>
            {downloadName ? <small>{`已下载 ${downloadName}`}</small> : null}
          </div>
        </div>
      ) : value.audio_state === 'expired' ? (
        <div className="error">音频已过保留期；请求、用量与费用记录保留，需要重新生成。</div>
      ) : (
        <div className="error">
          {value.state === 'unavailable'
            ? '结果无法取回：供应商已完成合成但产品未能取回文件。'
            : value.state === 'submit_unknown'
              ? '提交结果未知：可能已受理、可能已产生费用；产品没有自动重试。'
              : value.state === 'failed'
                ? '本次后台配音失败；请修改输入后以新的操作标识重新提交。'
                : '结果获取中，页面会自动刷新。'}
        </div>
      )}
      {value.state === 'failed' || value.state === 'submit_unknown' || value.state === 'unavailable' ? (
        <small>原文不保存：重新生成需要重新输入文本并以新的操作标识提交，页面不会自动重试。</small>
      ) : null}
      <div className="actions">
        <button type="button" onClick={() => onLog(id)}>在调用日志中核对</button>
      </div>
    </div>
  );
}
