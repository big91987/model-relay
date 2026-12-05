import { useCallback, useEffect, useRef, useState } from 'react';
import { useConsole } from '../shared/context';
import { ConsoleError, errorMessage } from '../shared/errors';
import { money } from '../shared/format';

// “文字设计音色”区域（issue #184, 设计 §3.1）：描述/试听文本表单、可用候选、
// 设计记录与详情。描述与试听文本只驻留本组件内存；页面不保存、不写浏览器
// 存储、不把十六进制音频交给浏览器。候选按当前租户 + 当前创建者读取。

const promptLimit = 2000;
const previewLimit = 500;
const displayLimit = 64;

const stateText: Record<string, string> = {
  accepted: '已受理，等待生成',
  generating: '正在调用上游设计音色',
  previewing: '已生成音色，正在准备试听',
  ready: '可用',
  failed: '失败',
  creation_unknown: '设计结果未知',
  deleting: '正在删除音色',
  delete_failed: '删除失败；音色仍可用',
  delete_unknown: '删除结果未知；已禁止合成',
  deleted: '已删除',
};

const reasonText: Record<string, string> = {
  unauthorized: '当前 Key 不可用于该语音模型：请换用已指派且已授权的 Key。',
  model_unavailable: '该语音模型已停用或不存在，请联系平台管理员。',
  model_not_speech: '该模型不是语音模型，不能用于文字设计。',
  model_forbidden: '当前 Key 未被授权该语音模型，请联系平台管理员。',
  speech_design_disabled: '该语音模型未开启文字设计，请联系平台管理员开启并登记候选。',
  speech_design_candidate_required: '该语音模型尚未登记可做文字设计的上游候选。',
  speech_price_required: '该语音模型未发布字符单价，请联系平台管理员。',
  provider_auth_failed: '上游鉴权失败，请联系运营者核对绑定上游凭据。',
  provider_rate_limited: '上游限流，请稍后重试。',
  provider_balance_insufficient: '上游余额不足，请联系运营者。',
  provider_unavailable: '上游服务暂时不可用。',
  provider_invalid_params: '上游判定描述或试听文本不符合要求，请调整后重新提交。',
  speech_design_creation_unknown: '设计结果未知：可能已在厂商侧生成音色并产生费用，产品不会自动重试。',
  speech_design_conflict: '厂商返回的音色标识已被其他候选占用，产品按结果未知处理，不会自动重试。',
  speech_design_interrupted: '设计被中断，请以新的操作标识重新提交。',
  speech_design_prompt_required: '请输入音色描述。',
  speech_design_prompt_too_long: '音色描述不能超过 2000 个字符。',
  speech_design_preview_required: '请输入试听文本。',
  speech_design_preview_too_long: '试听文本不能超过 500 个字符。',
  speech_design_display_name_invalid: '显示名需为 1–64 个字符且不含控制字符；留空使用中性标签。',
  speech_design_not_selected: '请先显式选定一个可用候选，再发起朗读。',
  speech_design_check_unavailable: '当前状态不能执行只读核对。',
  speech_design_delete_unknown: '删除结果未知；在核对前不能选定或用于合成。',
  voice_unavailable: '该设计音色当前不可用。',
  voice_model_mismatch: '该设计音色不属于当前语音模型。',
  voice_upstream_unavailable: '该设计音色的绑定上游当前不可用。',
  voice_mode_unsupported: '当前提交方式不支持设计音色。',
  delete_in_progress: '删除正在进行中，请稍后刷新。',
  speech_audio_expired: '试听音频已过保留期。',
  speech_audio_unavailable: '试听暂不可用；可用该音色同步朗读。',
  speech_design_trial_invalid: '试听音频无法解码；候选仍可用，可直接朗读。',
  speech_design_trial_too_large: '试听音频超过产品上限；候选仍可用，可直接朗读。',
  speech_design_demo_unavailable: '试听暂不可用；候选仍可用，可直接朗读。',
  speech_design_deleted: '该音色已删除，不能再次选定或使用。',
  idempotency_conflict: '相同操作标识对应了不同输入，请刷新后重新提交。',
};

function correctionFor(code: string): string {
  return reasonText[code] ?? '请按提示修正后重试，或联系运营者。';
}

function stateLabel(state: string): string {
  return stateText[state] ?? state;
}

function feeText(value: any): string {
  return value === null || value === undefined ? '未知 / 待确认' : money(value);
}

// Equivalent to the server-side display-name rule: C0 control characters and
// DEL are rejected. Scanning code points keeps the check readable without a
// regular expression that contains control characters.
function hasControlCharacter(value: string): boolean {
  return [...value].some(character => {
    const code = character.codePointAt(0) ?? 0;
    return code <= 0x1f || code === 0x7f;
  });
}

export interface DesignModel {
  alias: string;
  speech_design_enabled?: boolean;
}

export interface DesignSelection {
  request_id: string;
  voice_id: string | null;
  display_name: string;
  state: string;
  valid: boolean;
  reason: string | null;
}

export interface DesignSectionProps {
  tenant: string;
  alias: string;
  keyID: string;
  models: DesignModel[] | null;
  keys: any[] | null;
  refreshToken: number;
  onSelectionChanged?: (selection: DesignSelection | null) => void;
  onUseVoice?: (selection: DesignSelection) => void;
}

export function SpeechDesignSection({ tenant, alias, keyID, models, keys, refreshToken, onSelectionChanged, onUseVoice }: DesignSectionProps) {
  const c = useConsole();
  const [available, setAvailable] = useState<any | null>(null);
  const [availableError, setAvailableError] = useState('');
  const [records, setRecords] = useState<any[] | null>(null);
  const [listError, setListError] = useState('');
  const [prompt, setPrompt] = useState('');
  const [previewText, setPreviewText] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [busy, setBusy] = useState(false);
  const [formError, setFormError] = useState('');
  const [demoAudio, setDemoAudio] = useState('');
  const [demoError, setDemoError] = useState('');
  const submittedOperation = useRef<{ fingerprint: string; operation: string } | null>(null);
  const availableEpoch = useRef(0);
  const recordsEpoch = useRef(0);

  const model = (models ?? []).find(entry => entry.alias === alias);
  const designEnabled = model?.speech_design_enabled === true;
  const keyReady = (keys ?? []).some(key => key?.usable && (key?.speech_models ?? []).includes(alias));

  const loadAvailable = useCallback(async () => {
    if (!tenant || !alias) return;
    const current = ++availableEpoch.current;
    try {
      const query = new URLSearchParams({ alias, ...(keyID ? { key: keyID } : {}) });
      const value = await c.api.request(`speech/designs/available?tenant=${encodeURIComponent(tenant)}&${query.toString()}`);
      if (current !== availableEpoch.current) return;
      setAvailable(value);
      setAvailableError('');
      onSelectionChanged?.(value?.selection?.request_id ? (value.selection as DesignSelection) : null);
    } catch (error) {
      if (current !== availableEpoch.current) return;
      setAvailable(null);
      const code = error instanceof ConsoleError ? error.code : 'invalid_request';
      setAvailableError(errorMessage(code));
      onSelectionChanged?.(null);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tenant, alias, keyID]);

  const loadRecords = useCallback(async () => {
    if (!tenant || !alias) return;
    const current = ++recordsEpoch.current;
    try {
      const value = await c.api.request(`speech/designs?tenant=${encodeURIComponent(tenant)}&alias=${encodeURIComponent(alias)}&limit=50`);
      if (current !== recordsEpoch.current) return;
      setRecords(Array.isArray(value.data) ? value.data : []);
      setListError('');
    } catch (error) {
      if (current !== recordsEpoch.current) return;
      setRecords([]);
      const code = error instanceof ConsoleError ? error.code : 'invalid_request';
      setListError(errorMessage(code));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tenant, alias]);

  const reload = useCallback(async () => {
    await Promise.all([loadAvailable(), loadRecords()]);
  }, [loadAvailable, loadRecords]);

  useEffect(() => {
    void reload();
    return () => {
      availableEpoch.current += 1;
      recordsEpoch.current += 1;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tenant, alias, keyID, refreshToken]);

  // Running designs refresh their real stage every 2 seconds; terminal rows stop.
  useEffect(() => {
    if (!records || !records.some(record => ['accepted', 'generating', 'previewing', 'deleting'].includes(record.state))) return;
    const timer = window.setTimeout(() => void reload(), 2000);
    return () => window.clearTimeout(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [records]);

  const promptCount = [...prompt.trim()].length;
  const previewCount = [...previewText.trim()].length;

  const submit = async () => {
    if (busy) return;
    setFormError('');
    if (!tenant) return setFormError('请先选择租户');
    if (!alias || !keyID) return setFormError('请先选择语音模型与 Key');
    if (!designEnabled) return setFormError(correctionFor('speech_design_disabled'));
    if (!keyReady) return setFormError(correctionFor('unauthorized'));
    if (available && available.can_design !== true) return setFormError(correctionFor(String(available.reason ?? 'speech_design_disabled')));
    if (!prompt.trim()) return setFormError(correctionFor('speech_design_prompt_required'));
    if (promptCount > promptLimit) return setFormError(correctionFor('speech_design_prompt_too_long'));
    if (!previewText.trim()) return setFormError(correctionFor('speech_design_preview_required'));
    if (previewCount > previewLimit) return setFormError(correctionFor('speech_design_preview_too_long'));
    if (displayName.trim() && ([...displayName.trim()].length > displayLimit || hasControlCharacter(displayName))) {
      return setFormError(correctionFor('speech_design_display_name_invalid'));
    }
    const current = JSON.stringify({ alias, keyID, prompt: prompt.trim(), preview: previewText.trim(), displayName: displayName.trim() });
    const same = submittedOperation.current?.fingerprint === current;
    const operation = same ? submittedOperation.current!.operation : crypto.randomUUID();
    submittedOperation.current = { operation, fingerprint: current };
    setBusy(true);
    try {
      await c.api.request(
        `speech/designs?tenant=${encodeURIComponent(tenant)}`,
        'POST',
        { alias, prompt, preview_text: previewText, display_name: displayName },
        operation,
        { keyID },
      );
      submittedOperation.current = null;
      setPrompt('');
      setPreviewText('');
      setDisplayName('');
      setDemoAudio('');
      setDemoError('');
      await reload();
    } catch (error) {
      const code = error instanceof ConsoleError ? error.code : '';
      // A network failure is an unknown result: keep the same operation id so a
      // refresh reads the accepted row back instead of creating a second one.
      setFormError(`${error instanceof Error ? error.message : String(error)}${code ? ` ${correctionFor(code)}` : '提交结果未知，请刷新记录确认；不要直接重复提交。'}`);
    } finally {
      setBusy(false);
    }
  };

  const action = async (record: any, suffix: string, operation = '') => {
    try {
      const value = await c.api.request(
        `speech/designs/${encodeURIComponent(record.request_id)}/${suffix}?tenant=${encodeURIComponent(tenant)}`,
        'POST',
        {},
        operation,
        { keyID },
      );
      setDemoError('');
      await reload();
      return value;
    } catch (error) {
      const code = error instanceof ConsoleError ? error.code : '';
      c.notice(`${error instanceof Error ? error.message : String(error)}${code ? ` ${correctionFor(code)}` : ''}`);
      await reload();
      return null;
    }
  };

  const select = async (record: any) => {
    const value = await action(record, 'selection');
    if (value) onSelectionChanged?.(value as DesignSelection);
  };

  const useVoice = async (record: any) => {
    if (record.selected !== true) {
      const selected = await action(record, 'selection');
      if (!selected) return;
    }
    onUseVoice?.({
      request_id: record.request_id,
      voice_id: record.voice_id,
      display_name: record.display_name,
      state: record.state,
      valid: true,
      reason: null,
    });
  };

  const remove = async (record: any) => {
    if (!window.confirm('删除该设计音色后不能再用它生成音频；历史请求、费用与未过期试听音频仍保留。继续删除？')) return;
    await action(record, 'deletion', crypto.randomUUID());
  };

  const check = async (record: any) => {
    await action(record, 'check');
  };

  const playDemo = (record: any) => {
    setDemoError('');
    if (record.demo_state !== 'ready') {
      setDemoError(record.demo_state === 'expired' ? correctionFor('speech_audio_expired') : correctionFor('speech_design_demo_unavailable'));
      return;
    }
    setDemoAudio(c.api.url(c.scoped(`speech/designs/${encodeURIComponent(record.request_id)}/trial`)));
  };

  const openDetail = async (record: any) => {
    try {
      const value = await c.api.request(c.scoped(`speech/designs/${encodeURIComponent(record.request_id)}`));
      c.detail(`设计音色 · ${record.display_name}`, (
        <SpeechDesignDetail value={value} onLog={id => { c.setFilters({ request_id: id }); c.navigate('records'); }} />
      ));
    } catch (error) {
      c.notice(error instanceof Error ? error.message : String(error));
    }
  };

  const voices = Array.isArray(available?.voices) ? available.voices : [];
  const availableReason = available?.can_design === false ? String(available.reason ?? '') : '';
  const emptyReason = !designEnabled
    ? '当前语音模型未开启文字设计。平台管理员可在模型托管中开启并登记可设计候选。'
    : !keyReady
      ? '当前 Key 不可用于该语音模型，无法发起设计。'
      : availableReason
        ? correctionFor(availableReason)
        : '暂无可用设计候选。先在下方输入描述并提交一次设计。';

  return (
    <div className="card" data-speech-design-section data-speech-design-enabled={designEnabled ? '1' : '0'}>
      <h2>文字设计音色</h2>
      <small>用文字描述想要的音色并显式提交一次设计；成功后可试听并明确选定，再另行朗读新文本。描述与试听文本只用一次，不写入日志、导出或浏览器存储；试听只在产品内播放。</small>
      <form
        data-speech-design-form
        onSubmit={event => {
          event.preventDefault();
          void submit();
        }}
      >
        <label htmlFor="speech-design-prompt">音色描述（1–{promptLimit} 个字符）</label>
        <textarea id="speech-design-prompt" data-sensitive="true" data-speech-design-prompt value={prompt} onChange={event => setPrompt(event.target.value)} />
        <small><span data-speech-design-prompt-count>{promptCount}</span>/{promptLimit} 字符（Unicode 码点，服务端复算）</small>
        <label htmlFor="speech-design-preview">试听文本（1–{previewLimit} 个字符）</label>
        <textarea id="speech-design-preview" data-sensitive="true" data-speech-design-preview value={previewText} onChange={event => setPreviewText(event.target.value)} />
        <small><span data-speech-design-preview-count>{previewCount}</span>/{previewLimit} 字符（厂商公开上限）</small>
        <label htmlFor="speech-design-name">显示名（可选，1–{displayLimit} 个字符，仅自己可见）</label>
        <input id="speech-design-name" data-speech-design-name value={displayName} maxLength={displayLimit} onChange={event => setDisplayName(event.target.value)} />
        {formError ? <div className="error" data-speech-design-form-error>{formError}</div> : null}
        <div className="actions">
          <button type="submit" className="primary" data-speech-design-submit data-speech-design-submit-busy={busy ? '1' : '0'} disabled={busy || !designEnabled || !keyReady}>
            {busy ? '正在提交…' : '提交设计'}
          </button>
        </div>
      </form>
      {availableError ? <div className="error">{availableError}</div> : null}

      <h3>可用候选</h3>
      <small>{availableReason ? correctionFor(availableReason) : '只列出当前创建者在本模型下可用的候选；选定是独立免费操作，不调用厂商、不生成音频。'}</small>
      <div role="region" aria-label="文字设计可用候选" className="table-scroll">
        <table data-speech-design-available>
          <thead>
            <tr><th>显示名</th><th>voice_id</th><th>状态</th><th>试听</th><th>费用</th><th>选定</th><th>操作</th></tr>
          </thead>
          <tbody>
            {voices.length === 0 ? (
              <tr><td colSpan={7}>{emptyReason}</td></tr>
            ) : (
              voices.map((voice: any) => (
                <tr key={voice.request_id} data-speech-design-available-item data-speech-design-id={voice.request_id} data-speech-design-selected={voice.selected ? '1' : '0'}>
                  <td>{voice.display_name}</td>
                  <td>{voice.voice_id}</td>
                  <td>{stateLabel(voice.state)}</td>
                  <td>
                    <button type="button" data-speech-design-demo-audio onClick={() => playDemo(voice)} disabled={voice.demo_state !== 'ready'}>
                      {voice.demo_state === 'ready' ? '试听' : '试听不可用'}
                    </button>
                  </td>
                  <td>{feeText(voice.fee_micro_usd)}</td>
                  <td>{voice.selected ? '当前选定' : <button type="button" data-speech-design-select onClick={() => void select(voice)}>选定</button>}</td>
                  <td>
                    <button type="button" data-speech-design-use-voice onClick={() => void useVoice(voice)}>用此音色朗读</button>
                    <button type="button" data-speech-design-detail onClick={() => void openDetail(voice)}>详情</button>
                    <button type="button" data-speech-design-delete onClick={() => void remove(voice)}>删除</button>
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>

      <h3>设计记录</h3>
      {listError ? <div className="error" data-speech-design-list-error>{listError}</div> : null}
      <div role="region" aria-label="文字设计记录" className="table-scroll">
        <table data-speech-design-records>
          <thead>
            <tr><th>时间</th><th>显示名</th><th>voice_id</th><th>状态</th><th>试听</th><th>费用</th><th>操作</th></tr>
          </thead>
          <tbody>
            {records === null ? (
              <tr><td colSpan={7}>正在读取设计记录…</td></tr>
            ) : records.length === 0 ? (
              <tr><td colSpan={7}>暂无设计记录。提交一次设计后会显示真实阶段、试听与费用依据。</td></tr>
            ) : (
              records.map(record => (
                <tr key={record.request_id} data-speech-design-record data-speech-design-id={record.request_id} data-speech-design-state={record.state} data-speech-design-demo-state={record.demo_state}>
                  <td>{record.created_at ?? '—'}</td>
                  <td>{record.display_name}</td>
                  <td>{record.voice_id ?? '—'}</td>
                  <td>{stateLabel(record.state)}</td>
                  <td>
                    <button type="button" data-speech-design-demo-audio onClick={() => playDemo(record)} disabled={record.demo_state !== 'ready'}>
                      {record.demo_state === 'ready' ? '试听' : record.demo_state === 'expired' ? '试听已过期' : '试听不可用'}
                    </button>
                  </td>
                  <td>{feeText(record.fee_micro_usd)}</td>
                  <td>
                    <button type="button" data-speech-design-detail onClick={() => void openDetail(record)}>详情</button>
                    {record.state === 'creation_unknown' ? <button type="button" data-speech-design-check onClick={() => void check(record)}>只读核对</button> : null}
                    {(record.state === 'ready' || record.state === 'delete_failed' || record.state === 'delete_unknown') ? (
                      <button type="button" data-speech-design-delete onClick={() => void remove(record)}>删除</button>
                    ) : null}
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
      {demoError ? <div className="error" data-speech-design-demo-error>{demoError}</div> : null}
      {demoAudio ? <audio controls preload="none" src={demoAudio} data-speech-design-demo-player /> : null}
    </div>
  );
}

export function SpeechDesignDetail({ value, onLog }: { value: any; onLog: (id: string) => void }) {
  return (
    <div data-speech-design-detail-panel>
      <dl>
        <dt>请求标识</dt><dd>{value.request_id}</dd>
        <dt>状态</dt><dd>{stateLabel(value.state)}</dd>
        <dt>显示名</dt><dd>{value.display_name}</dd>
        <dt>voice_id</dt><dd>{value.voice_id ?? '—'}</dd>
        <dt>绑定模型 / 上游</dt><dd>{`${value.provider_model || value.alias} / #${value.upstream_id}`}</dd>
        <dt>描述 / 试听字符</dt><dd>{`${value.prompt_characters ?? '—'} / ${value.preview_characters ?? '—'}`}</dd>
        <dt>字符用量</dt><dd>{value.usage_characters ?? '未知（待上游回执）'}</dd>
        <dt>平台费用</dt><dd>{`${feeText(value.fee_micro_usd)}（${value.fee_source ?? 'unknown'}）`}</dd>
        <dt>试听字符费</dt><dd>{`${value.preview_fee_status ?? 'unknown'} · ${feeText(value.preview_fee_micro_usd)}`}</dd>
        <dt>设计单价</dt><dd>{value.voice_fee_micro_usd === null || value.voice_fee_micro_usd === undefined ? '未配置' : money(value.voice_fee_micro_usd)}</dd>
        <dt>试听状态</dt><dd>{`${value.demo_state}${value.demo_error ? `（${correctionFor(value.demo_error)}）` : ''}`}</dd>
        <dt>选定</dt><dd>{value.selected ? '当前选定' : value.selection_invalidated_reason ? correctionFor(value.selection_invalidated_reason) : '未选定'}</dd>
        <dt>失败原因</dt><dd>{value.error_code ? correctionFor(value.error_code) : '—'}</dd>
        <dt>阶段时间</dt><dd>{`受理 ${value.created_at ?? '—'}；生成 ${value.generating_at ?? '—'} → ${value.generated_at ?? '—'}；最近变化 ${value.state_changed_at ?? '—'}`}</dd>
      </dl>
      {value.state === 'creation_unknown' ? (
        <div className="error">设计结果未知：可能已在厂商侧生成音色并产生费用。产品不会自动重试；如确需重试，请重新输入描述并以新的操作标识显式提交。</div>
      ) : null}
      <div className="actions">
        <button type="button" onClick={() => onLog(value.request_id)}>在调用日志中核对</button>
      </div>
    </div>
  );
}
