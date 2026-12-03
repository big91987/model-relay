import { useCallback, useEffect, useRef, useState } from 'react';
import { useConsole } from '../shared/context';
import { ConsoleError, errorMessage } from '../shared/errors';
import { characterCount, list, money } from '../shared/format';

// 语音合成页（issue #174、#178）：选择可用 Key 与已授权语音模型，由服务端用
// 上游凭据查询系统音色，输入文本并调整语速/音量/音调后提交流式朗读。页面
// 先受理（POST stream=true），再用同源 <audio> 打开一次性音频流，第一段音频
// 到达即开始播放；停止会立即静音断流并调用幂等停止端点。文本与音频不写浏览器
// 存储或 URL；切换租户/Key/模型会清空音色、结果与在途媒体。

const TEXT_LIMIT = 10000;
const SPEED_MIN = 0.5;
const SPEED_MAX = 2;
const VOL_MIN = 0.1;
const VOL_MAX = 10;
const PITCH_MIN = -12;
const PITCH_MAX = 12;
const STATUS_POLL_MS = 2000;

type SpeechPhase = 'idle' | 'preparing' | 'connecting' | 'generating' | 'blocked' | 'stopping' | 'completed' | 'stopped' | 'failed';

// 失败码 → 纠正方向。原因文本来自共享词典。
const corrections: Record<string, string> = {
  text_required: '请输入要合成的文本。',
  text_too_long: '请将文本缩短到 10000 个字符以内。',
  invalid_speech_parameter: '请把语速、音量或音调调整到标注范围内。',
  invalid_voice: '请重新查询音色后选择一个有效音色。',
  model_not_speech: '请选择语音合成模型。',
  model_forbidden: '请联系管理员为该 Key 授权此语音模型。',
  model_unavailable: '该模型已停用，请选择其他已授权语音模型。',
  route_candidate_required: '请联系管理员为该语音模型配置可用上游。',
  speech_price_required: '请联系管理员为该语音模型发布字符单价。',
  unauthorized: '请确认使用本租户内可用且已指派的 Key。',
  tenant_paused: '该租户已暂停，请联系平台管理员。',
  idempotency_conflict: '检测到同一操作标识的不同输入，请重新生成新的操作标识。',
  provider_auth_failed: '上游鉴权失败，请联系运营者检查凭据配置。',
  provider_balance_insufficient: '上游账户余额不足，请联系运营者处理。',
  provider_rate_limited: '上游限流，请稍后重试。',
  provider_content_rejected: '上游拒绝了当前文本，请修改文本后重试。',
  provider_invalid_params: '上游拒绝了当前参数，请按提示修正。',
  provider_voice_invalid: '上游未返回有效系统音色，请重新查询。',
  provider_timeout: '上游响应超时，请稍后重试。',
  provider_unavailable: '上游服务暂时不可用，请稍后重试。',
  provider_audio_invalid: '上游返回的音频无效，请重新生成；费用以调用日志回执为准。',
  provider_stream_invalid: '上游流式响应格式错误，请重新生成；费用以调用日志回执为准。',
  provider_stream_incomplete: '上游在完成前中断了音频流，请重新生成；费用以调用日志回执为准。',
  speech_audio_too_large: '生成的音频超过大小上限，已停止本次播放；费用以调用日志回执为准。',
  stream_stopped: '朗读已停止。停止会尽力取消上游，但不保证供应商停止计费；费用以调用日志回执为准。',
  stream_not_opened: '音频流未被打开，本次请求已取消。',
  stream_unavailable: '音频流已结束或已被取走，请重新生成。',
  provider_error: '上游返回错误，请稍后重试。',
  speech_audio_expired: '音频已过保留期，请使用新的操作标识重新生成。',
};

function correctionFor(code: string): string {
  return corrections[code] ?? '请按错误原因修正后重试，或联系运营者。';
}

function parseNumber(value: string, fallback: number): number | null {
  if (value.trim() === '') return fallback;
  const parsed = Number(value);
  return Number.isFinite(parsed) ? parsed : null;
}

const phaseText: Record<SpeechPhase, string> = {
  idle: '待提交',
  preparing: '正在受理…',
  connecting: '正在连接上游音频…',
  generating: '正在生成并播放…',
  blocked: '浏览器已阻止自动播放',
  stopping: '正在停止…',
  completed: '已完成',
  stopped: '已停止',
  failed: '失败',
};

function terminalPhase(state: string): SpeechPhase {
  if (state === 'success') return 'completed';
  if (state === 'stopped') return 'stopped';
  return 'failed';
}

export function SpeechPage() {
  const c = useConsole();
  const [models, setModels] = useState<any[] | null>(null);
  const [catalogError, setCatalogError] = useState('');
  const [catalogNonce, setCatalogNonce] = useState(0);
  const [keys, setKeys] = useState<any[] | null>(null);
  const [keyError, setKeyError] = useState('');
  const [keyID, setKeyID] = useState('');
  const [alias, setAlias] = useState('');
  const [voices, setVoices] = useState<any[] | null>(null);
  const [voiceError, setVoiceError] = useState('');
  const [voiceCorrection, setVoiceCorrection] = useState('');
  const [fetchedAt, setFetchedAt] = useState('');
  const [voicesCached, setVoicesCached] = useState(false);
  const [voiceID, setVoiceID] = useState('');
  const [text, setText] = useState('');
  const [speed, setSpeed] = useState('');
  const [vol, setVol] = useState('');
  const [pitch, setPitch] = useState('');
  const [busy, setBusy] = useState(false);
  const busyRef = useRef(false);
  const [formError, setFormError] = useState('');
  const [result, setResult] = useState<any>(null);
  const [phase, setPhase] = useState<SpeechPhase>('idle');
  const phaseRef = useRef<SpeechPhase>('idle');
  const [audioSrc, setAudioSrc] = useState('');
  const audioRef = useRef<HTMLAudioElement | null>(null);
  const [schemaRequired, setSchemaRequired] = useState(false);
  const [audioDownload, setAudioDownload] = useState('');
  const submitted = useRef<{ operation: string; fingerprint: string } | null>(null);
  const voiceEpoch = useRef(0);
  const playbackEpoch = useRef(0);
  const objectURL = useRef('');

  const characters = characterCount(text);
  const selectedModel = models?.find(model => model.alias === alias);
  const priced = selectedModel?.tenant_character_rate !== null && selectedModel?.tenant_character_rate !== undefined;
  const availableKeys = (keys ?? []).filter(key => key?.usable && (key?.speech_models ?? []).includes(alias));
  const selectedKey = availableKeys.find(key => key.id === keyID);
  const eligibleModels = (models ?? []).filter(model => !keys || (keys ?? []).some(key => key.usable && (key.speech_models ?? []).includes(model.alias)));
  const streaming = phase === 'connecting' || phase === 'generating' || phase === 'blocked';
  const stoppable = streaming || phase === 'stopping';

  const setPhaseSafe = useCallback((next: SpeechPhase) => {
    phaseRef.current = next;
    setPhase(next);
  }, []);

  // 目录与 Key 随当前租户读取；失败保留可重试入口。
  useEffect(() => {
    let alive = true;
    setCatalogError('');
    setKeyError('');
    setModels(null);
    setKeys(null);
    c.collection(c.scoped('catalog'))
      .then((values: any[]) => {
        if (!alive) return;
        const speech = values.filter(entry => entry.enabled && entry.kind === 'speech');
        setModels(speech);
        if (speech.length && !speech.some(entry => entry.alias === alias)) setAlias(speech[0].alias);
      })
      .catch(error => {
        if (!alive) return;
        if ((error as any)?.code === 'storage_schema_required') setSchemaRequired(true);
        setCatalogError(error instanceof Error ? error.message : String(error));
      });
    c.collection(c.tenantPath('keys'))
      .then((values: any[]) => {
        if (!alive) return;
        setKeys(values);
        const usable = values.filter(entry => entry.usable);
        if (usable.length && !usable.some(entry => entry.id === keyID)) setKeyID(usable[0].id);
      })
      .catch(error => {
        if (!alive) return;
        setKeyError(error instanceof Error ? error.message : String(error));
      });
    return () => {
      alive = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [catalogNonce, c.tenant]);

  // Keep the selected key inside the keys authorized for the selected model;
  // a usable key alone is not enough because voice lookup requires the grant.
  useEffect(() => {
    if (!keys || !alias) return;
    const usable = keys.filter(key => key?.usable && (key?.speech_models ?? []).includes(alias));
    if (!usable.some(key => key.id === keyID)) setKeyID(usable[0]?.id ?? '');
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [keys, alias, keyID]);

  // 立即静音并断流：移除 src 会中止浏览器媒体请求，服务端上下文随之取消并
  // 结算停止；同时清空轮询与下载地址。播放器元素保留供再次渲染。
  const releaseAudio = useCallback(() => {
    const audio = audioRef.current;
    if (audio) {
      try {
        audio.pause();
      } catch {
        // jsdom 或浏览器拒绝暂停时仍然移除 src。
      }
      audio.removeAttribute('src');
      try {
        audio.load();
      } catch {
        // 未实现 load() 的环境忽略。
      }
    }
    setAudioSrc('');
  }, []);

  // 选择 Key/模型/租户变化时清空旧音色、结果与在途播放；迟到的音色响应由
  // epoch 丢弃，迟到的媒体/轮询回调由 playbackEpoch 丢弃。
  const resetSelection = useCallback(() => {
    voiceEpoch.current += 1;
    playbackEpoch.current += 1;
    setVoices(null);
    setVoiceError('');
    setVoiceCorrection('');
    setFetchedAt('');
    setVoicesCached(false);
    setVoiceID('');
    setResult(null);
    setFormError('');
    setPhaseSafe('idle');
    releaseAudio();
    submitted.current = null;
  }, [releaseAudio, setPhaseSafe]);

  useEffect(() => {
    resetSelection();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [alias, keyID, c.tenant]);

  // 离开页面（卸载）时立即断流：暂停并移除媒体源会中止浏览器读流，服务端
  // 请求上下文随之取消并按停止结算。这里直接操作元素，避免卸载后再设置状态。
  useEffect(() => () => {
    playbackEpoch.current += 1;
    const audio = audioRef.current;
    if (audio) {
      try {
        audio.pause();
      } catch {
        // 忽略未实现 pause() 的环境。
      }
      audio.removeAttribute('src');
      try {
        audio.load();
      } catch {
        // 忽略未实现 load() 的环境。
      }
    }
    if (objectURL.current) URL.revokeObjectURL(objectURL.current);
    objectURL.current = '';
  }, []);

  const loadVoices = useCallback(async (refresh: boolean) => {
    if (!c.tenant || !alias || !keyID) return;
    const epoch = ++voiceEpoch.current;
    setVoiceError('');
    setVoiceCorrection('');
    try {
      const query = new URLSearchParams({ alias, key: keyID, ...(refresh ? { refresh: '1' } : {}) });
      const value = await c.api.request(`speech/voices?tenant=${encodeURIComponent(c.tenant)}&${query.toString()}`);
      if (epoch !== voiceEpoch.current) return;
      setVoices(list(value.voices));
      setFetchedAt(value.fetched_at ?? '');
      setVoicesCached(value.cached === true);
      const current = (value.voices ?? []).find((voice: any) => voice.voice_id === voiceID);
      setVoiceID(current?.voice_id ?? value.voices?.[0]?.voice_id ?? '');
    } catch (error) {
      if (epoch !== voiceEpoch.current) return;
      const code = error instanceof ConsoleError ? error.code : 'invalid_request';
      if (code === 'storage_schema_required') setSchemaRequired(true);
      setVoices(null);
      setVoiceError(errorMessage(code));
      setVoiceCorrection(correctionFor(code));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [alias, keyID, c.tenant, voiceID]);

  // 任一选择就绪后自动查询音色；数据库版本不足时不发起。
  useEffect(() => {
    if (!schemaRequired && alias && keyID && c.tenant) void loadVoices(false);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [alias, keyID, c.tenant, schemaRequired]);

  // 受理后把 <audio> 指向一次性流并尝试自动播放。被浏览器策略拒绝时显示
  // 显式「开始播放」，保留同一 src 与已缓冲数据，不新建请求。
  useEffect(() => {
    if (!audioSrc) return;
    const audio = audioRef.current;
    if (!audio) return;
    const epoch = playbackEpoch.current;
    let result: any;
    try {
      result = audio.play();
    } catch {
      if (epoch === playbackEpoch.current) setPhaseSafe('blocked');
      return;
    }
    if (result && typeof result.catch === 'function') {
      result.catch(() => {
        if (epoch !== playbackEpoch.current) return;
        if (phaseRef.current === 'connecting' || phaseRef.current === 'generating') setPhaseSafe('blocked');
      });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [audioSrc]);

  const readBack = useCallback(async (requestID: string) => {
    const epoch = playbackEpoch.current;
    const value = await c.api.request(c.scoped(`speech/syntheses/${encodeURIComponent(requestID)}`));
    if (epoch !== playbackEpoch.current) return null;
    setResult((current: any) => ({ ...(current ?? {}), ...value }));
    return value;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [c.tenant]);

  // 生成期间每 2 秒回读终态与费用；停止端点响应是权威终态，不再轮询。
  useEffect(() => {
    if (!result?.request_id || !streaming) return;
    const requestID = result.request_id;
    const epoch = playbackEpoch.current;
    let failures = 0;
    let stopped = false;
    const timer = setInterval(async () => {
      try {
        const value = await readBack(requestID);
        if (!value || stopped || epoch !== playbackEpoch.current) return;
        failures = 0;
        if (value.state !== 'started') {
          stopped = true;
          setPhaseSafe(terminalPhase(value.state));
          if (value.state !== 'success' && value.state !== 'stopped') setFormError(correctionFor(value.error_code));
        }
      } catch {
        if (epoch !== playbackEpoch.current) return;
        failures += 1;
        if (failures >= 3) {
          setFormError('状态未知，请在调用日志核对本次请求。');
          failures = 0;
        }
      }
    }, STATUS_POLL_MS);
    return () => {
      stopped = true;
      clearInterval(timer);
    };
  }, [result?.request_id, streaming, readBack, setPhaseSafe]);

  const fingerprint = () => JSON.stringify({ alias, keyID, voiceID, text, speed, vol, pitch });

  const submit = async () => {
    if (busyRef.current) return;
    // The button props also disable submission, but a click that lands between
    // the accepted response and the next render must not start a second
    // generation. The phase is authoritative for the whole stream lifecycle.
    const currentPhase = phaseRef.current;
    if (currentPhase === 'preparing' || currentPhase === 'connecting' || currentPhase === 'generating' || currentPhase === 'blocked' || currentPhase === 'stopping') return;
    setFormError('');
    if (!c.tenant) return setFormError('请先选择租户');
    if (!alias) return setFormError('请先选择语音模型');
    if (!keyID) return setFormError('没有可用 Key：请先创建并授权语音模型的 Key');
    if (!priced) return setFormError('该语音模型未定价：请联系管理员发布字符单价');
    if (!voiceID) return setFormError('请选择系统音色');
    if (text.trim() === '') return setFormError('请输入要合成的文本');
    if (characters > TEXT_LIMIT) return setFormError(`文本超过 ${TEXT_LIMIT} 个字符上限`);
    const speedValue = parseNumber(speed, 1);
    if (speedValue === null || speedValue < SPEED_MIN || speedValue > SPEED_MAX) return setFormError(`语速需在 ${SPEED_MIN}–${SPEED_MAX} 之间`);
    const volValue = parseNumber(vol, 1);
    if (volValue === null || volValue < VOL_MIN || volValue > VOL_MAX) return setFormError(`音量需在 ${VOL_MIN}–${VOL_MAX} 之间`);
    const pitchValue = parseNumber(pitch, 0);
    if (pitchValue === null || pitchValue < PITCH_MIN || pitchValue > PITCH_MAX) return setFormError(`音调需在 ${PITCH_MIN}–${PITCH_MAX} 之间`);
    busyRef.current = true;
    setBusy(true);
    releaseAudio();
    setResult(null);
    setPhaseSafe('preparing');
    playbackEpoch.current += 1;
    const epoch = playbackEpoch.current;
    // 同输入重试复用操作标识以便安全读回；任何输入变化都会产生新标识。
    const current = fingerprint();
    const same = submitted.current?.fingerprint === current;
    const operation = same ? submitted.current!.operation : crypto.randomUUID();
    submitted.current = { operation, fingerprint: current };
    try {
      const value = await c.api.request(
        `speech/syntheses?tenant=${encodeURIComponent(c.tenant)}`,
        'POST',
        { alias, voice_id: voiceID, text, speed: speedValue, vol: volValue, pitch: pitchValue, stream: true },
        operation,
        { keyID },
      );
      if (epoch !== playbackEpoch.current) return;
      // 明确的受理响应结束本次操作标识；下一次用户生成使用新标识。
      submitted.current = null;
      setResult(value);
      if (value?.stream_url && value?.request_id) {
        setPhaseSafe('connecting');
        setAudioSrc(c.api.url(c.scoped(value.stream_url)));
      } else if (value?.state === 'started') {
        // 幂等回放不返回 stream_url（不会开启第二条上游流）。这里只回读同一
        // 请求的终态，保留停止入口，不猜测或重放流地址。
        setPhaseSafe('connecting');
      } else {
        setPhaseSafe(terminalPhase(value?.state ?? 'failed'));
      }
      setFormError('');
    } catch (error) {
      if (epoch !== playbackEpoch.current) return;
      const code = error instanceof ConsoleError ? error.code : '';
      if (code) submitted.current = null;
      if (code === 'storage_schema_required') setSchemaRequired(true);
      setPhaseSafe('failed');
      setFormError(`${error instanceof Error ? error.message : String(error)}${code ? ` ${correctionFor(code)}` : '写入结果未知，请使用同一操作标识安全读回，不要重复提交。'}`);
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  };

  const startPlayback = () => {
    const audio = audioRef.current;
    if (!audio) return;
    const epoch = playbackEpoch.current;
    try {
      const playing = audio.play();
      if (playing && typeof playing.catch === 'function') {
        playing.catch(() => {
          if (epoch === playbackEpoch.current) setPhaseSafe('blocked');
        });
      }
    } catch {
      setPhaseSafe('blocked');
    }
  };

  const stop = async () => {
    if (!result?.request_id || phaseRef.current === 'stopping') return;
    const requestID = result.request_id;
    const epoch = playbackEpoch.current;
    setPhaseSafe('stopping');
    releaseAudio();
    try {
      const value = await c.api.request(c.scoped(`speech/syntheses/${encodeURIComponent(requestID)}/stop`), 'POST', {}, crypto.randomUUID());
      if (epoch !== playbackEpoch.current) return;
      setResult((current: any) => ({ ...(current ?? {}), ...value }));
      setPhaseSafe(value?.state === 'success' ? 'completed' : 'stopped');
      if (value?.error_code && value.error_code !== 'stream_stopped') setFormError(correctionFor(value.error_code));
    } catch (error) {
      if (epoch !== playbackEpoch.current) return;
      const code = error instanceof ConsoleError ? error.code : '';
      // 媒体已断流；停止端点失败时如实显示「已停止（终态待回读）」。
      setPhaseSafe('stopped');
      setFormError(`${error instanceof Error ? error.message : String(error)}${code ? ` ${correctionFor(code)}` : '停止结果未知，请在调用日志核对。'}`);
    }
  };

  const onMediaPlaying = () => {
    if (phaseRef.current === 'connecting' || phaseRef.current === 'blocked') setPhaseSafe('generating');
  };

  const onMediaTimeUpdate = () => {
    if (phaseRef.current === 'connecting' || phaseRef.current === 'blocked') setPhaseSafe('generating');
  };

  const onMediaError = async () => {
    if (!result?.request_id) return;
    if (phaseRef.current !== 'connecting' && phaseRef.current !== 'generating' && phaseRef.current !== 'blocked') return;
    const requestID = result.request_id;
    const epoch = playbackEpoch.current;
    releaseAudio();
    try {
      const value = await readBack(requestID);
      if (!value || epoch !== playbackEpoch.current) return;
      if (value.state === 'started') {
        // 本地播放失败也要取消上游：调用幂等停止端点，避免后台继续生成。
        try {
          const projection = await c.api.request(c.scoped(`speech/syntheses/${encodeURIComponent(requestID)}/stop`), 'POST', {}, crypto.randomUUID());
          if (epoch === playbackEpoch.current && projection) setResult((current: any) => ({ ...(current ?? {}), ...projection }));
        } catch {
          // 忽略：终态由回读与调用日志核对。
        }
        if (epoch !== playbackEpoch.current) return;
        setPhaseSafe('failed');
        setFormError(correctionFor('provider_stream_incomplete'));
        return;
      }
      setPhaseSafe(terminalPhase(value.state));
      if (value.state !== 'success' && value.state !== 'stopped') setFormError(correctionFor(value.error_code));
    } catch (error) {
      if (epoch !== playbackEpoch.current) return;
      setPhaseSafe('failed');
      setFormError(error instanceof Error ? error.message : String(error));
    }
  };

  const replay = () => {
    if (!result?.request_id) return;
    playbackEpoch.current += 1;
    setAudioSrc(c.api.url(c.scoped(`speech/syntheses/${encodeURIComponent(result.request_id)}/audio`)));
  };

  const download = async () => {
    if (!result?.request_id) return;
    try {
      const blob = await c.api.download(c.scoped(`speech/syntheses/${encodeURIComponent(result.request_id)}/audio?download=1`));
      const address = URL.createObjectURL(blob);
      const anchor = document.createElement('a');
      anchor.href = address;
      anchor.download = `${result.voice_id || 'speech'}-${String(result.request_id).slice(0, 8)}.mp3`;
      anchor.click();
      if (objectURL.current) URL.revokeObjectURL(objectURL.current);
      objectURL.current = address;
      setAudioDownload(anchor.download);
    } catch (error) {
      setFormError(error instanceof Error ? error.message : String(error));
    }
  };

  const audioStateText = result?.audio_state === 'ready' ? result.retained_until ?? '未知' : '未保留完整音频';
  const usageUnknownText = phase === 'stopped' ? '未知（待确认）' : '未知（待上游回执）';

  return (
    <section>
      {schemaRequired ? <div className="error">当前存储版本较低：语音合成需要先按部署契约显式升级存储（升级后本页可用）。</div> : null}
      <form
        id="speech-form"
        className="card"
        onSubmit={event => {
          event.preventDefault();
          void submit();
        }}
      >
        <label htmlFor="speech-model">语音模型</label>
        <select id="speech-model" required value={alias} onChange={event => setAlias(event.target.value)} disabled={!eligibleModels.length}>
          {models === null ? (
            catalogError ? <option value="">目录读取失败</option> : <option value="">正在读取模型目录…</option>
          ) : eligibleModels.length === 0 ? (
            <option value="">待配置：尚无你获准的语音模型</option>
          ) : (
            eligibleModels.map(model => (
              <option key={model.alias} value={model.alias}>
                {model.alias}{model.tenant_character_rate === null || model.tenant_character_rate === undefined ? '（未定价）' : `（${money(model.tenant_character_rate)}/百万字符）`}
              </option>
            ))
          )}
        </select>
        <small>{catalogError ? `读取模型目录失败：${catalogError}` : models === null ? '' : eligibleModels.length === 0 ? '待配置：请先在模型托管中创建 kind=speech 模型、授权本租户并给 Key 授权。' : priced ? '仅显示当前租户已授权且你的 Key 可用的语音模型。' : '该模型未定价：请联系平台管理员发布字符单价后才能生成。'}</small>
        {catalogError ? <button type="button" onClick={() => setCatalogNonce(value => value + 1)}>重新读取目录</button> : null}

        <label htmlFor="speech-key">本次使用的 Key</label>
        <select id="speech-key" required value={keyID} onChange={event => setKeyID(event.target.value)} disabled={!availableKeys.length}>
          {keys === null ? (
            <option value="">正在读取 Key…</option>
          ) : availableKeys.length === 0 ? (
            <option value="">无可用 Key</option>
          ) : (
            availableKeys.map(key => <option key={key.id} value={key.id}>{`${key.name}（${key.hint ?? key.id.slice(0, 8)}）`}</option>)
          )}
        </select>
        <small>{keyError ? `读取 Key 失败：${keyError}` : availableKeys.length === 0 ? '无可用 Key：请创建启用且用于语音模型的 Key，并由管理员授权。' : `仅携带 Key 标识，不展示或传输 Key 密钥。${selectedKey ? `当前 Key：${selectedKey.name}` : ''}`}</small>

        <label htmlFor="speech-voice">系统音色</label>
        <select id="speech-voice" required value={voiceID} onChange={event => setVoiceID(event.target.value)} disabled={!voices?.length}>
          {voices === null ? (
            voiceError ? <option value="">音色查询失败</option> : alias && keyID ? <option value="">正在查询上游系统音色…</option> : <option value="">请先选择模型与 Key</option>
          ) : voices.length === 0 ? (
            <option value="">上游未返回系统音色</option>
          ) : (
            voices.map(voice => <option key={voice.voice_id} value={voice.voice_id}>{voice.voice_name ? `${voice.voice_name}（${voice.voice_id}）` : voice.voice_id}</option>)
          )}
        </select>
        <small>{fetchedAt ? `音色获取时间：${fetchedAt}${voicesCached ? '（缓存）' : ''}` : '音色由服务端使用该上游凭据实时查询；查询结果不代表账号权限长期有效。'}</small>
        {voiceError ? <div className="error" data-speech-voice-error>{voiceError} {voiceCorrection}</div> : null}
        <button type="button" onClick={() => void loadVoices(true)} disabled={!alias || !keyID || !c.tenant}>重新查询音色</button>

        <label htmlFor="speech-text">文本</label>
        <textarea id="speech-text" data-sensitive="true" required value={text} onChange={event => setText(event.target.value)} />
        <small><span data-speech-char-count>{characters}</span>/{TEXT_LIMIT} 字符（Unicode 码点，前后端同一算法）</small>

        <label htmlFor="speech-speed">语速 speed（0.5–2.0，默认 1.0）</label>
        <input id="speech-speed" type="text" inputMode="decimal" autoComplete="off" placeholder="1.0" value={speed} onChange={event => setSpeed(event.target.value)} />
        <label htmlFor="speech-vol">音量 vol（0.1–10，默认 1.0）</label>
        <input id="speech-vol" type="text" inputMode="decimal" autoComplete="off" placeholder="1.0" value={vol} onChange={event => setVol(event.target.value)} />
        <label htmlFor="speech-pitch">音调 pitch（-12–12，默认 0）</label>
        <input id="speech-pitch" type="text" inputMode="numeric" autoComplete="off" placeholder="0" value={pitch} onChange={event => setPitch(event.target.value)} />
        <small>输出格式固定为 MP3；第一段音频到达即开始播放，停止会立即静音并尽力取消上游。</small>

        {formError ? <div className="error" data-speech-form-error>{formError}</div> : null}
        <div className="actions">
          <button type="submit" className="primary" data-speech-submit data-speech-busy={busy ? '1' : '0'} disabled={busy || !priced || !availableKeys.length || !voices?.length || phase === 'preparing' || streaming || phase === 'stopping'}>
            生成并朗读
          </button>
        </div>
      </form>

      {result ? (
        <div className="card" data-speech-result>
          <h2>本次朗读</h2>
          <dl className="speech-result">
            <dt>状态</dt><dd data-speech-state={phase} data-speech-status-text>{phaseText[phase]}</dd>
            <dt>Request ID</dt><dd data-speech-request-id>{result.request_id}</dd>
            <dt>音色</dt><dd>{result.voice_name ? `${result.voice_name}（${result.voice_id}）` : result.voice_id}</dd>
            <dt>字符用量</dt><dd data-speech-usage>{result.usage_characters === null || result.usage_characters === undefined ? usageUnknownText : result.usage_characters}</dd>
            <dt>平台费用</dt><dd data-speech-fee>{result.fee_micro_usd === null || result.fee_micro_usd === undefined ? usageUnknownText : money(result.fee_micro_usd)}</dd>
            <dt>音频保留至</dt><dd>{audioStateText}</dd>
          </dl>
          {phase === 'blocked' ? (
            <>
              <div className="error" data-speech-autoplay-hint>浏览器已阻止自动播放：点击「开始播放」继续（音频已缓冲，不会重新生成）。</div>
              <div className="actions">
                <button type="button" data-speech-autoplay onClick={startPlayback}>开始播放</button>
              </div>
            </>
          ) : null}
          {stoppable ? (
            <div className="actions">
              <button type="button" data-speech-stop onClick={() => void stop()} disabled={phase === 'stopping'}>停止朗读</button>
              <small>停止会尽力取消上游，但不保证供应商停止计费；费用以调用日志回执为准。</small>
            </div>
          ) : null}
          {audioSrc ? (
            <audio
              ref={audioRef}
              controls
              preload="auto"
              src={audioSrc}
              data-speech-audio
              data-speech-stream={phase === 'connecting' || phase === 'generating' || phase === 'blocked' ? '1' : '0'}
              onPlaying={onMediaPlaying}
              onTimeUpdate={onMediaTimeUpdate}
              onError={() => void onMediaError()}
            />
          ) : null}
          {phase === 'completed' && result.audio_state === 'ready' ? (
            <div className="actions">
              <button type="button" data-speech-replay onClick={replay}>从头试听</button>
              <button type="button" data-speech-download onClick={() => void download()}>下载 MP3</button>
              <button type="button" data-speech-log-link onClick={() => { c.setFilters({ request_id: result.request_id }); c.navigate('records'); }}>在调用日志核对</button>
            </div>
          ) : (
            <div className="actions">
              <button type="button" data-speech-log-link onClick={() => { c.setFilters({ request_id: result.request_id }); c.navigate('records'); }}>在调用日志核对</button>
            </div>
          )}
          {audioDownload ? <small data-speech-download-name>{`已下载 ${audioDownload}`}</small> : null}
        </div>
      ) : null}
    </section>
  );
}
