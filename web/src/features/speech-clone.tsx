import { useCallback, useEffect, useRef, useState } from 'react';
import { useConsole } from '../shared/context';
import { ConsoleError, errorMessage } from '../shared/errors';
import { money } from '../shared/format';
import { gatewayKeyHeaders } from '../shared/api';
import { probeSpeechSample } from '../shared/speech-audio';

// “我的专属音色”区域（issue #182, 设计 §3.1）：样音创建表单、创建记录列表与
// 详情。样音只在提交时经同一请求送入产品接口；页面不保存文件名、不生成对象
// URL、不写浏览器存储。记录只显示当前租户 + 当前创建者的数据。

const demoTextLimit = 10000;
const stateText: Record<string, string> = {
  accepted: '已受理，等待上传样音',
  uploading: '正在上传样音到上游',
  uploaded: '样音已上传，准备复刻',
  cloning: '正在复刻音色',
  fetching_demo: '复刻成功，正在取回试听音频',
  ready: '可用',
  failed: '失败',
  creation_unknown: '创建结果未知',
  deleting: '正在删除音色',
  delete_failed: '删除失败；音色仍可用',
  delete_unknown: '删除结果未知；已禁止合成',
  deleted: '已删除',
};

const correction: Record<string, string> = {
  speech_clone_disabled: '该模型未开启声音复刻，请联系平台管理员。',
  speech_clone_candidate_required: '该模型尚未登记可复刻的上游候选。',
  speech_clone_consent_required: '请先确认你已获得样音中说话人的使用授权。',
  speech_clone_sample_required: '请选择一个样音文件。',
  speech_clone_sample_format_invalid: '样音需为真实 MP3、M4A 或 WAV 容器（按内容识别）。',
  speech_clone_sample_too_short: '样音时长至少 10 秒。',
  speech_clone_sample_too_long: '样音时长不能超过 5 分钟。',
  speech_clone_sample_too_large: '样音不能超过 20 MB。',
  speech_clone_display_name_invalid: '显示名需为 1–64 个字符且不含控制字符。',
  speech_clone_demo_text_required: '请输入用于试听的文本。',
  speech_clone_demo_text_too_long: '试听文本不能超过 10000 个字符。',
  speech_price_required: '该模型未发布字符单价，请联系平台管理员。',
  model_forbidden: '当前 Key 未被授权该语音模型。',
  unauthorized: '请确认使用本租户内可用且已指派的 Key。',
  forbidden: '当前角色不能创建专属音色。',
  not_found: '未找到该创建记录。',
  voice_mode_unsupported: '后台长文本暂不支持专属音色。',
  voice_unavailable: '该音色当前不可用。',
  delete_in_progress: '删除正在进行中，请稍后刷新。',
  speech_clone_check_unavailable: '当前状态不能执行只读核对。',
  provider_auth_failed: '上游鉴权失败，请联系运营者。',
  provider_rate_limited: '上游限流，请稍后重试。',
  provider_balance_insufficient: '上游余额不足，请联系运营者。',
  provider_timeout: '上游响应超时；若为创建结果未知，请勿直接重复提交。',
  provider_unavailable: '上游服务暂时不可用。',
  speech_clone_creation_unknown: '创建结果未知：可能已产生音色或费用，产品不会自动重试。',
  speech_clone_abandoned: '创建已取消。',
  speech_clone_interrupted: '创建被中断，请以新的操作标识重新创建。',
  speech_audio_expired: '试听音频已过保留期。',
};

function correctionFor(code: string): string {
  return correction[code] ?? '请按提示修正后重试，或联系运营者。';
}

function cloneStateText(state: string): string {
  return stateText[state] ?? state;
}

function formatDuration(milliseconds: unknown): string {
  if (typeof milliseconds !== 'number' || !Number.isFinite(milliseconds)) return '—';
  return `${(milliseconds / 1000).toFixed(3)} 秒`;
}

function formatBytes(bytes: unknown): string {
  if (typeof bytes !== 'number') return '—';
  return `${bytes} 字节`;
}

export interface CloneModel {
  alias: string;
  speech_clone_enabled?: boolean;
}

export interface CloneSectionProps {
  tenant: string;
  alias: string;
  keyID: string;
  models: CloneModel[] | null;
  keys: any[] | null;
  refreshToken: number;
  onChanged?: () => void;
  onUseVoice?: (voiceID: string) => void;
}

export function SpeechCloneSection({ tenant, alias, keyID, models, keys, refreshToken, onChanged, onUseVoice }: CloneSectionProps) {
  const c = useConsole();
  const [records, setRecords] = useState<any[] | null>(null);
  const [listError, setListError] = useState('');
  const [showCreate, setShowCreate] = useState(false);
  const [displayName, setDisplayName] = useState('');
  const [demoText, setDemoText] = useState('');
  const [consent, setConsent] = useState(false);
  const [sample, setSample] = useState<{ file: File; format: string; durationMs: number; bytes: number } | null>(null);
  const [sampleError, setSampleError] = useState('');
  const [busy, setBusy] = useState(false);
  const [formError, setFormError] = useState('');
  const [demoAudio, setDemoAudio] = useState('');
  const [demoError, setDemoError] = useState('');
  const fileInput = useRef<HTMLInputElement | null>(null);
  const submittedOperation = useRef<{ fingerprint: string; operation: string } | null>(null);
  const epoch = useRef(0);

  const enabledModel = (models ?? []).find(model => model.alias === alias);
  const cloneEnabled = enabledModel?.speech_clone_enabled === true;
  const keyReady = (keys ?? []).some(key => key?.usable && (key?.speech_models ?? []).includes(alias));

  const load = useCallback(async () => {
    if (!tenant) return;
    const current = ++epoch.current;
    try {
      const value = await c.api.request(`speech/clones?tenant=${encodeURIComponent(tenant)}&limit=50`);
      if (current !== epoch.current) return;
      setRecords(Array.isArray(value.data) ? value.data : []);
      setListError('');
    } catch (error) {
      if (current !== epoch.current) return;
      setRecords([]);
      setListError(errorMessage(error instanceof ConsoleError ? error.code : 'invalid_request'));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tenant]);

  useEffect(() => {
    void load();
    return () => {
      epoch.current += 1;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tenant, refreshToken]);

  // 运行中的创建记录每 2 秒刷新一次真实阶段；终态后停止轮询。
  useEffect(() => {
    if (!records || !records.some(record => ['accepted', 'uploading', 'uploaded', 'cloning', 'fetching_demo', 'deleting'].includes(record.state))) return;
    const timer = window.setTimeout(() => void load(), 2000);
    return () => window.clearTimeout(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [records]);

  const pickFile = async (file: File | null) => {
    setSampleError('');
    setSample(null);
    if (!file) return;
    try {
      const buffer = new Uint8Array(await file.arrayBuffer());
      const check = probeSpeechSample(buffer);
      if (!check.ok) {
        setSampleError(correctionFor(check.code));
        return;
      }
      setSample({ file, format: check.sample.format, durationMs: check.sample.durationMs, bytes: check.sample.bytes });
    } catch {
      setSampleError('无法读取所选文件。');
    }
  };

  const fingerprint = () => JSON.stringify({ alias, keyID, displayName: displayName.trim(), demoText: demoText.trim(), consent, bytes: sample?.bytes ?? 0, type: sample?.format ?? '' });

  const submit = async () => {
    if (busy) return;
    setFormError('');
    if (!tenant) return setFormError('请先选择租户');
    if (!alias || !keyID) return setFormError('请先选择语音模型与 Key');
    if (!cloneEnabled) return setFormError(correctionFor('speech_clone_disabled'));
    if (!keyReady) return setFormError(correctionFor('unauthorized'));
    if (!displayName.trim()) return setFormError(correctionFor('speech_clone_display_name_invalid'));
    if (!demoText.trim()) return setFormError(correctionFor('speech_clone_demo_text_required'));
    if ([...demoText.trim()].length > demoTextLimit) return setFormError(correctionFor('speech_clone_demo_text_too_long'));
    if (!consent) return setFormError(correctionFor('speech_clone_consent_required'));
    if (!sample) return setFormError(correctionFor('speech_clone_sample_required'));
    const current = fingerprint();
    const same = submittedOperation.current?.fingerprint === current;
    const operation = same ? submittedOperation.current!.operation : crypto.randomUUID();
    submittedOperation.current = { operation, fingerprint: current };
    setBusy(true);
    try {
      const form = new FormData();
      form.set('alias', alias);
      form.set('display_name', displayName);
      form.set('demo_text', demoText);
      form.set('consent', 'voice_clone_v1');
      // 固定通用文件名，不使用用户文件名。
      form.set('sample', sample.file, `sample.${sample.format}`);
      await c.api.upload(`speech/clones?tenant=${encodeURIComponent(tenant)}`, form, { operation, headers: gatewayKeyHeaders(keyID) });
      submittedOperation.current = null;
      setDisplayName('');
      setDemoText('');
      setConsent(false);
      setSample(null);
      setSampleError('');
      if (fileInput.current) fileInput.current.value = '';
      setDemoAudio('');
      setDemoError('');
      setShowCreate(false);
      await load();
      onChanged?.();
    } catch (error) {
      const code = error instanceof ConsoleError ? error.code : '';
      setFormError(`${error instanceof Error ? error.message : String(error)}${code ? ` ${correctionFor(code)}` : ''}`);
    } finally {
      setBusy(false);
    }
  };

  const action = async (record: any, suffix: string, method = 'POST') => {
    try {
      const value = await c.api.request(
        `speech/clones/${encodeURIComponent(record.request_id)}/${suffix}?tenant=${encodeURIComponent(tenant)}`,
        method,
        {},
        crypto.randomUUID(),
        { keyID },
      );
      setDemoError('');
      await load();
      onChanged?.();
      return value;
    } catch (error) {
      const code = error instanceof ConsoleError ? error.code : '';
      c.notice(`${error instanceof Error ? error.message : String(error)}${code ? ` ${correctionFor(code)}` : ''}`);
      await load();
      return null;
    }
  };

  const remove = async (record: any) => {
    if (!window.confirm('删除该音色后不能再用它生成音频；历史请求、费用与未过期音频仍保留。继续删除？')) return;
    await action(record, 'deletion');
  };

  const playDemo = (record: any) => {
    setDemoError('');
    if (record.demo_state !== 'ready') {
      setDemoError(record.demo_state === 'expired' ? correctionFor('speech_audio_expired') : '试听暂不可用（音色已创建）。');
      return;
    }
    setDemoAudio(c.api.url(c.scoped(`speech/clones/${encodeURIComponent(record.request_id)}/demo`)));
  };

  const openDetail = async (record: any) => {
    try {
      const value = await c.api.request(c.scoped(`speech/clones/${encodeURIComponent(record.request_id)}`));
      c.detail(`专属音色 · ${record.voice_id}`, <SpeechCloneDetail value={value} onLog={id => { c.setFilters({ request_id: id }); c.navigate('records'); }} />);
    } catch (error) {
      c.notice(error instanceof Error ? error.message : String(error));
    }
  };

  const emptyReason = !cloneEnabled
    ? '当前语音模型未开启声音复刻。平台管理员可在模型托管中开启并登记可复刻候选。'
    : !keyReady
      ? '当前 Key 不可用于该语音模型，无法创建专属音色。'
      : '暂无专属音色记录。创建成功后可在此试听、删除或在朗读页选择。';

  return (
    <div className="card" data-speech-clone-section data-speech-clone-enabled={cloneEnabled ? '1' : '0'}>
      <h2>我的专属音色</h2>
      <small>样音仅用于本次复刻调用，上传后立即从产品服务器删除；记录只保留格式、时长与字节数。显示名只对你可见，音频与费用可在调用日志核对。</small>
      <div className="actions">
        <button type="button" data-speech-clone-toggle onClick={() => setShowCreate(value => !value)} disabled={!cloneEnabled || !keyReady}>
          {showCreate ? '收起创建表单' : '创建专属音色'}
        </button>
      </div>
      {showCreate ? (
        <form
          data-speech-clone-form
          onSubmit={event => {
            event.preventDefault();
            void submit();
          }}
        >
          <small>
            当前模型：<span data-speech-clone-model>{alias || '未选择'}</span>；Key：<span data-speech-clone-key>{keyID ? '已选择（仅标识）' : '未选择'}</span>
          </small>
          <label htmlFor="speech-clone-name">显示名（1–64 个字符，仅自己可见）</label>
          <input id="speech-clone-name" data-speech-clone-name value={displayName} maxLength={64} onChange={event => setDisplayName(event.target.value)} />
          <label htmlFor="speech-clone-file">样音文件（MP3/M4A/WAV，10 秒–5 分钟，≤20 MB）</label>
          <input
            id="speech-clone-file"
            data-speech-clone-file
            type="file"
            accept="audio/mpeg,audio/mp4,audio/wav,.mp3,.m4a,.wav"
            onChange={event => void pickFile(event.target.files?.[0] ?? null)}
          />
          {sample ? (
            <small data-speech-clone-sample-meta>
              已选择样音：{sample.format.toUpperCase()} · {formatDuration(sample.durationMs)} · {formatBytes(sample.bytes)}
            </small>
          ) : null}
          {sampleError ? <div className="error" data-speech-clone-sample-error>{sampleError}</div> : null}
          <label htmlFor="speech-clone-demo-text">试听文本（1–10000 个字符；建议与后续朗读不同的文本）</label>
          <textarea id="speech-clone-demo-text" data-speech-clone-demo-text value={demoText} onChange={event => setDemoText(event.target.value)} />
          <label>
            <input type="checkbox" data-speech-clone-consent checked={consent} onChange={event => setConsent(event.target.checked)} />
            我已获得该样音中说话人的使用授权
          </label>
          {formError ? <div className="error" data-speech-clone-form-error>{formError}</div> : null}
          <div className="actions">
            <button type="submit" className="primary" data-speech-clone-submit data-speech-busy={busy ? '1' : '0'} disabled={busy}>
              {busy ? '正在提交…' : '提交创建'}
            </button>
          </div>
        </form>
      ) : null}

      {listError ? <div className="error">{listError}</div> : null}
      <div role="region" aria-label="专属音色创建记录" className="table-scroll">
        <table data-speech-clone-records>
          <thead>
            <tr><th>时间</th><th>显示名</th><th>voice_id</th><th>模型</th><th>状态</th><th>费用</th><th>操作</th></tr>
          </thead>
          <tbody>
            {records === null ? (
              <tr><td colSpan={7}>正在读取创建记录…</td></tr>
            ) : records.length === 0 ? (
              <tr><td colSpan={7}>{emptyReason}</td></tr>
            ) : (
              records.map(record => (
                <tr key={record.request_id} data-speech-clone-record data-speech-clone-id={record.request_id} data-speech-clone-state={record.state} data-speech-clone-demo-state={record.demo_state}>
                  <td>{record.created_at ?? '—'}</td>
                  <td>{record.display_name ?? '—'}</td>
                  <td>{record.voice_id}</td>
                  <td>{record.alias}</td>
                  <td>{cloneStateText(record.state)}</td>
                  <td>{record.fee_micro_usd === null || record.fee_micro_usd === undefined ? '未知 / 待确认' : money(record.fee_micro_usd)}</td>
                  <td>
                    <button type="button" data-speech-clone-detail onClick={() => void openDetail(record)}>详情</button>
                    <button type="button" data-speech-clone-demo-audio onClick={() => playDemo(record)} disabled={record.demo_state !== 'ready'}>
                      {record.demo_state === 'ready' ? '试听' : '试听不可用'}
                    </button>
                    {record.demo_state !== 'ready' && (record.state === 'ready' || record.state === 'delete_failed') ? (
                      <div className="speech-clone-recovery" data-speech-clone-demo-recovery>
                        <small data-speech-clone-demo-hint>音色已创建，试听暂不可用；可直接用此音色同步朗读。</small>
                        {onUseVoice ? (
                          <button type="button" data-speech-clone-use-voice onClick={() => onUseVoice(record.voice_id)}>
                            用此音色同步朗读
                          </button>
                        ) : null}
                      </div>
                    ) : null}
                    {record.state === 'ready' || record.state === 'delete_failed' ? (
                      <button type="button" data-speech-clone-delete onClick={() => void remove(record)}>删除</button>
                    ) : null}
                    {record.state === 'creation_unknown' ? (
                      <button type="button" data-speech-clone-check onClick={() => void action(record, 'check')}>只读核对</button>
                    ) : null}
                    {record.state === 'accepted' ? (
                      <button type="button" onClick={() => void action(record, 'abandon')}>取消创建</button>
                    ) : null}
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
      {demoError ? <div className="error">{demoError}</div> : null}
      {demoAudio ? <audio controls preload="none" src={demoAudio} data-speech-clone-demo-player /> : null}
    </div>
  );
}

export function SpeechCloneDetail({ value, onLog }: { value: any; onLog: (id: string) => void }) {
  return (
    <div data-speech-clone-detail-panel>
      <dl>
        <dt>请求标识</dt><dd>{value.request_id}</dd>
        <dt>状态</dt><dd>{cloneStateText(value.state)}</dd>
        <dt>显示名</dt><dd>{value.display_name ?? '—'}</dd>
        <dt>voice_id</dt><dd>{value.voice_id}</dd>
        <dt>绑定模型 / 上游</dt><dd>{`${value.provider_model || value.alias} / #${value.upstream_id}`}</dd>
        <dt>样音</dt><dd>{`${String(value.sample_format ?? '').toUpperCase()} · ${formatDuration(value.sample_duration_ms)} · ${formatBytes(value.sample_bytes)}`}</dd>
        <dt>试听字符</dt><dd>{value.demo_text_characters ?? '—'}</dd>
        <dt>字符用量</dt><dd>{value.usage_characters ?? '未知（待上游回执）'}</dd>
        <dt>平台费用</dt><dd>{value.fee_micro_usd === null || value.fee_micro_usd === undefined ? '未知 / 待确认' : `${money(value.fee_micro_usd)}（${value.fee_source ?? 'unknown'}）`}</dd>
        <dt>试听状态</dt><dd>{value.demo_state}{value.demo_error ? `（${value.demo_error}）` : ''}</dd>
        <dt>样音文件清理</dt><dd>{value.sample_file_state}{value.sample_file_error ? `（${value.sample_file_error}）` : ''}</dd>
        <dt>失败原因</dt><dd>{value.error_code ? correctionFor(value.error_code) : '—'}</dd>
        <dt>阶段时间</dt>
        <dd>{`受理 ${value.created_at ?? '—'}；上传完成 ${value.uploaded_at ?? '—'}；复刻 ${value.clone_started_at ?? '—'} → ${value.cloned_at ?? '—'}；试听取回 ${value.demo_fetched_at ?? '—'}；删除 ${value.deleted_at ?? '—'}`}</dd>
      </dl>
      {value.error_code ? <div className="error">{correctionFor(value.error_code)}</div> : null}
      <div className="actions">
        <button type="button" onClick={() => onLog(value.request_id)}>在调用日志中核对</button>
      </div>
    </div>
  );
}
