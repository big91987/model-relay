import { useCallback, useEffect, useRef, useState } from 'react';
import { useConsole } from '../shared/context';
import { usePageReadback } from '../shared/pageReadback';
import { ConsoleError, errorMessage } from '../shared/errors';
import { characterCount, list, money, speechCountedCharacters } from '../shared/format';
import { SpeechAsyncDetail, SpeechAsyncTaskList, asyncStateText } from './speech-async';
import { SpeechCloneSection } from './speech-clone';
import { SpeechDesignSection, type DesignSelection } from './speech-design';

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

type SpeechMode = 'instant' | 'async';

export function SpeechPage() {
  const c = useConsole();
  const [mode, setMode] = useState<SpeechMode>('instant');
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
  const [voiceSource, setVoiceSource] = useState<'system' | 'cloned' | 'designed'>('system');
  const [designSelection, setDesignSelection] = useState<DesignSelection | null>(null);
  const [designRefresh, setDesignRefresh] = useState(0);
  const [clonedVoices, setClonedVoices] = useState<any[] | null>(null);
  const [clonedVoiceID, setClonedVoiceID] = useState('');
  const [clonedVoiceError, setClonedVoiceError] = useState('');
  const [cloneRefresh, setCloneRefresh] = useState(0);
  const cloneEpoch = useRef(0);
  const [text, setText] = useState('');
  const [speed, setSpeed] = useState('');
  const [vol, setVol] = useState('');
  const [pitch, setPitch] = useState('');
  const [busy, setBusy] = useState(false);
  const busyRef = useRef(false);
  const [formError, setFormError] = useState('');
  const [result, setResult] = useState<any>(null);
  const [asyncTask, setAsyncTask] = useState<any>(null);
  const [asyncRefresh, setAsyncRefresh] = useState(0);
  const [phase, setPhase] = useState<SpeechPhase>('idle');
  const phaseRef = useRef<SpeechPhase>('idle');
  const [audioSrc, setAudioSrc] = useState('');
  const audioRef = useRef<HTMLAudioElement | null>(null);
  const [schemaRequired, setSchemaRequired] = useState(false);
  const [audioDownload, setAudioDownload] = useState('');
  const submitted = useRef<{ operation: string; fingerprint: string } | null>(null);

  // Speech primary reads: the callable catalog and the selected tenant's keys.
  usePageReadback(models === null || keys === null, catalogError ? new Error(catalogError) : keyError ? new Error(keyError) : null);
  const voiceEpoch = useRef(0);
  const playbackEpoch = useRef(0);
  const objectURL = useRef('');

  const asyncMode = mode === 'async';
  const characters = characterCount(text);
  const countedCharacters = speechCountedCharacters(text);
  const selectedModel = models?.find(model => model.alias === alias);
  const priced = selectedModel?.tenant_character_rate !== null && selectedModel?.tenant_character_rate !== undefined;
  const availableKeys = (keys ?? []).filter(key => key?.usable && (key?.speech_models ?? []).includes(alias));
  const selectedKey = availableKeys.find(key => key.id === keyID);
  const asyncLimit: number | null = asyncMode ? (selectedModel?.async_speech_character_limit ?? null) : null;
  const overAsyncLimit = asyncMode && asyncLimit !== null && countedCharacters > asyncLimit;
  const eligibleModels = (models ?? []).filter(model => {
    if (asyncMode && !(model.async_speech_enabled === true && model.async_speech_character_limit !== null && model.async_speech_character_limit !== undefined)) return false;
    return !keys || (keys ?? []).some(key => key.usable && (key.speech_models ?? []).includes(model.alias));
  });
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
    cloneEpoch.current += 1;
    setClonedVoices(null);
    setClonedVoiceID('');
    setClonedVoiceError('');
    setDesignSelection(null);
    setResult(null);
    setFormError('');
    setPhaseSafe('idle');
    releaseAudio();
    submitted.current = null;
  }, [releaseAudio, setPhaseSafe]);

  useEffect(() => {
    resetSelection();
    setAsyncTask(null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [alias, keyID, c.tenant, mode]);

  // A mode switch filters the selectable models; if the current alias is no
  // longer offered in the new mode, select the first offered one. This never
  // submits anything and never deletes existing background tasks.
  useEffect(() => {
    if (!models) return;
    const offered = (models ?? []).filter(model => {
      if (mode === 'async' && !(model.async_speech_enabled === true && model.async_speech_character_limit !== null && model.async_speech_character_limit !== undefined)) return false;
      return !keys || (keys ?? []).some(key => key.usable && (key.speech_models ?? []).includes(model.alias));
    });
    if (!offered.some(model => model.alias === alias)) setAlias(offered[0]?.alias ?? '');
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mode, models, keys]);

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
  }, [alias, keyID, c.tenant, schemaRequired, mode]);

  // 专属音色目录与系统音色查询互不阻塞；失败只影响专属音色区。
  const loadClonedVoices = useCallback(async () => {
    if (!c.tenant || !alias || !keyID) return;
    const current = ++cloneEpoch.current;
    setClonedVoiceError('');
    try {
      const query = new URLSearchParams({ alias, key: keyID });
      const value = await c.api.request(`speech/clones/voices?tenant=${encodeURIComponent(c.tenant)}&${query.toString()}`);
      if (current !== cloneEpoch.current) return;
      const voices = list(value.voices);
      setClonedVoices(voices);
      setClonedVoiceID(currentID => voices.some((voice: any) => voice.voice_id === currentID) ? currentID : (voices[0]?.voice_id ?? ''));
    } catch (error) {
      if (current !== cloneEpoch.current) return;
      const code = error instanceof ConsoleError ? error.code : 'invalid_request';
      setClonedVoices([]);
      setClonedVoiceError(errorMessage(code));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [alias, keyID, c.tenant]);

  useEffect(() => {
    if (voiceSource !== 'cloned') return;
    void loadClonedVoices();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [voiceSource, alias, keyID, c.tenant, cloneRefresh]);

  // 后台长文本暂不支持专属/设计音色；切换时自动回到系统音色，不自动提交。
  useEffect(() => {
    if (asyncMode && voiceSource !== 'system') setVoiceSource('system');
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [asyncMode, voiceSource]);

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

  const fingerprint = () => JSON.stringify({ mode, alias, keyID, voiceID, text, speed, vol, pitch });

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
    if (voiceSource !== 'system' && asyncMode) return setFormError('后台长文本暂不支持专属/设计音色；请改用即时朗读');
    const activeVoiceID = voiceSource === 'cloned' ? clonedVoiceID : voiceSource === 'designed' ? (designSelection?.voice_id ?? '') : voiceID;
    if (!activeVoiceID) return setFormError(voiceSource === 'cloned' ? '请选择我的专属音色' : voiceSource === 'designed' ? '请先在设计候选中显式选定一个音色' : '请选择系统音色');
    if (voiceSource === 'designed' && designSelection?.valid === false) {
      return setFormError(correctionFor(designSelection.reason ?? 'voice_unavailable'));
    }
    if (text.trim() === '') return setFormError('请输入要合成的文本');
    if (asyncMode) {
      if (asyncLimit === null) return setFormError('该语音模型尚未开启后台长文本配音，请选择其他已开启模型');
      if (countedCharacters > asyncLimit) {
        // Local rejection keeps the input untouched; the server applies the same
        // counted rule and never truncates a submission.
        return setFormError(`当前 ${countedCharacters} / 上限 ${asyncLimit} 计数字符，请缩短或手动分段后重新提交；不会截断文本。`);
      }
    } else if (characters > TEXT_LIMIT) {
      return setFormError(`文本超过 ${TEXT_LIMIT} 个字符上限`);
    }
    const speedValue = parseNumber(speed, 1);
    if (speedValue === null || speedValue < SPEED_MIN || speedValue > SPEED_MAX) return setFormError(`语速需在 ${SPEED_MIN}–${SPEED_MAX} 之间`);
    const volValue = parseNumber(vol, 1);
    if (volValue === null || volValue < VOL_MIN || volValue > VOL_MAX) return setFormError(`音量需在 ${VOL_MIN}–${VOL_MAX} 之间`);
    const pitchValue = parseNumber(pitch, 0);
    if (pitchValue === null || pitchValue < PITCH_MIN || pitchValue > PITCH_MAX) return setFormError(`音调需在 ${PITCH_MIN}–${PITCH_MAX} 之间`);
    busyRef.current = true;
    setBusy(true);
    releaseAudio();
    if (!asyncMode) setResult(null);
    setPhaseSafe('preparing');
    playbackEpoch.current += 1;
    const epoch = playbackEpoch.current;
    // 同输入重试复用操作标识以便安全读回；任何输入变化都会产生新标识。
    const current = fingerprint();
    const same = submitted.current?.fingerprint === current;
    const operation = same ? submitted.current!.operation : crypto.randomUUID();
    submitted.current = { operation, fingerprint: current };
    if (asyncMode) {
      try {
        const value = await c.api.request(
          `speech/async-syntheses?tenant=${encodeURIComponent(c.tenant)}`,
          'POST',
          { alias, voice_id: activeVoiceID, input_mode: 'text', text, speed: speedValue, vol: volValue, pitch: pitchValue },
          operation,
          { keyID },
        );
        if (epoch !== playbackEpoch.current) return;
        // The server returned a durable projection (including submit_unknown).
        // It ends this operation identity; the page never resubmits it.
        submitted.current = null;
        setAsyncTask(value);
        setAsyncRefresh(value => value + 1);
        setFormError('');
      } catch (error) {
        if (epoch !== playbackEpoch.current) return;
        const code = error instanceof ConsoleError ? error.code : '';
        if (code) submitted.current = null;
        if (code === 'storage_schema_required') setSchemaRequired(true);
        setFormError(`${error instanceof Error ? error.message : String(error)}${code ? ` ${correctionFor(code)}` : '提交结果未知，请先刷新任务列表确认是否已创建；不要直接重复提交。'}`);
      } finally {
        busyRef.current = false;
        setBusy(false);
      }
      return;
    }
    try {
      const value = await c.api.request(
        `speech/syntheses?tenant=${encodeURIComponent(c.tenant)}`,
        'POST',
        { alias, voice_id: activeVoiceID, text, speed: speedValue, vol: volValue, pitch: pitchValue, stream: voiceSource === 'system' },
        operation,
        { keyID },
      );
      if (epoch !== playbackEpoch.current) return;
      // 明确的受理响应结束本次操作标识；下一次用户生成使用新标识。
      submitted.current = null;
      setResult(value);
      if (voiceSource !== 'system') {
        // 专属/设计音色走同步生成：响应即终态，音频经产品端点播放/下载。
        const terminal = terminalPhase(value?.state ?? 'failed');
        setPhaseSafe(terminal);
        if (terminal === 'completed' && value?.audio_state === 'ready' && value?.request_id) {
          setAudioSrc(c.api.url(c.scoped(`speech/syntheses/${encodeURIComponent(value.request_id)}/audio`)));
        }
        if (terminal === 'failed') setFormError(correctionFor(value?.error_code ?? 'provider_error'));
      } else if (value?.stream_url && value?.request_id) {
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

  const openLog = (id: string) => {
    c.setFilters({ request_id: id });
    c.navigate('records');
  };

  const openAsyncDetail = async (id: string) => {
    try {
      const value = await c.api.request(c.scoped(`speech/async-syntheses/${encodeURIComponent(id)}`));
      c.detail(`后台配音任务 · ${id}`, <SpeechAsyncDetail value={value} onLog={openLog} />);
    } catch (error) {
      c.notice(error instanceof Error ? error.message : String(error));
    }
  };

  const audioStateText = result?.audio_state === 'ready' ? result.retained_until ?? '未知' : '未保留完整音频';
  const usageUnknownText = phase === 'stopped' ? '未知（待确认）' : '未知（待上游回执）';

  return (
    <section>
      {schemaRequired ? <div className="error">当前存储版本较低：语音合成需要先按部署契约显式升级存储（升级后本页可用）。</div> : null}
      <SpeechDesignSection
        key={`design:${c.tenant}:${alias}:${keyID}`}
        tenant={c.tenant}
        alias={alias}
        keyID={keyID}
        models={models}
        keys={keys}
        refreshToken={designRefresh}
        onSelectionChanged={selection => setDesignSelection(selection)}
        onUseVoice={() => {
          // 选定已在设计卡内完成；这里只切换来源，不自动提交。
          setMode('instant');
          setVoiceSource('designed');
          setFormError('');
        }}
      />
      <SpeechCloneSection
        key={`${c.tenant}:${alias}:${keyID}`}
        tenant={c.tenant}
        alias={alias}
        keyID={keyID}
        models={models}
        keys={keys}
        refreshToken={cloneRefresh}
        onChanged={() => setCloneRefresh(value => value + 1)}
        onUseVoice={voiceID => {
          // 试听不可用时仍可用已创建音色朗读：切到即时同步模式并选中该音色，
          // 不自动提交，也不重新发起复刻或试听取回。
          setMode('instant');
          setVoiceSource('cloned');
          setClonedVoiceID(voiceID);
          setFormError('');
        }}
      />
      <form
        id="speech-form"
        className="card"
        onSubmit={event => {
          event.preventDefault();
          void submit();
        }}
      >
        <fieldset className="speech-mode" data-speech-mode={mode}>
          <legend>提交方式</legend>
          <label>
            <input type="radio" name="speech-mode" value="instant" checked={!asyncMode} onChange={() => setMode('instant')} />
            即时朗读（同步/流式）
          </label>
          <label>
            <input type="radio" name="speech-mode" value="async" checked={asyncMode} onChange={() => setMode('async')} />
            后台长文本配音
          </label>
          <small>两种方式共用 Key、模型、音色与参数；切换不会自动提交，也不会取消已存在的后台任务。</small>
        </fieldset>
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
        <small>{catalogError ? `读取模型目录失败：${catalogError}` : models === null ? '' : eligibleModels.length === 0 ? (asyncMode ? '待配置：管理员需先在模型托管中为该语音模型开启「长文本配置」并设置计数字符上限，再授权本租户与 Key。' : '待配置：请先在模型托管中创建 kind=speech 模型、授权本租户并给 Key 授权。') : priced ? (asyncMode ? '仅显示已开启后台长文本配音、当前租户已授权且你的 Key 可用的语音模型。' : '仅显示当前租户已授权且你的 Key 可用的语音模型。') : '该模型未定价：请联系平台管理员发布字符单价后才能生成。'}</small>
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

        <fieldset className="speech-mode" data-speech-source={voiceSource}>
          <legend>音色来源</legend>
          <label>
            <input type="radio" name="speech-source" value="system" checked={voiceSource === 'system'} onChange={() => setVoiceSource('system')} />
            系统音色（上游目录）
          </label>
          <label>
            <input type="radio" name="speech-source" value="cloned" checked={voiceSource === 'cloned'} onChange={() => setVoiceSource('cloned')} disabled={asyncMode} />
            我的专属音色{asyncMode ? '（后台长文本暂不支持）' : ''}
          </label>
          <label>
            <input type="radio" name="speech-source" value="designed" checked={voiceSource === 'designed'} onChange={() => setVoiceSource('designed')} disabled={asyncMode} />
            我的设计音色{asyncMode ? '（后台长文本暂不支持）' : ''}
          </label>
        </fieldset>
        {voiceSource === 'designed' ? (
          <>
            <label htmlFor="speech-design-voice">我的设计音色（仅使用当前显式选定）</label>
            <div data-speech-design-voice-select data-speech-design-selected={designSelection?.valid ? '1' : '0'}>
              {designSelection?.voice_id ? (
                <small>{`${designSelection.display_name}（${designSelection.voice_id}）${designSelection.valid ? '' : `：${correctionFor(designSelection.reason ?? 'voice_unavailable')}`}`}</small>
              ) : (
                <small>尚未选定：请在上方「文字设计音色」的可用候选中显式选定一个，选定不会触发设计或计费。</small>
              )}
            </div>
            <button type="button" onClick={() => setDesignRefresh(value => value + 1)} disabled={!alias || !keyID || !c.tenant}>刷新设计候选与选定</button>
          </>
        ) : null}
        {voiceSource === 'cloned' ? (
          <>
            <label htmlFor="speech-clone-voice">我的专属音色</label>
            <select
              id="speech-clone-voice"
              data-speech-clone-voice-select
              value={clonedVoiceID}
              onChange={event => setClonedVoiceID(event.target.value)}
              disabled={!clonedVoices?.length}
            >
              {clonedVoices === null ? (
                <option value="">正在读取专属音色…</option>
              ) : clonedVoices.length === 0 ? (
                <option value="">暂无可用专属音色</option>
              ) : (
                clonedVoices.map(voice => <option key={voice.voice_id} value={voice.voice_id}>{`${voice.display_name ?? '专属音色'}（${voice.voice_id}）`}</option>)
              )}
            </select>
            <small>专属音色仅支持即时同步生成；完成后通过产品音频端点播放，不提供流式停止语义。系统音色查询失败不影响这里。</small>
            {clonedVoiceError ? <div className="error" data-speech-clone-voice-error>{clonedVoiceError}</div> : null}
            <button type="button" onClick={() => setCloneRefresh(value => value + 1)} disabled={!alias || !keyID || !c.tenant}>刷新专属音色</button>
          </>
        ) : (
          <>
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
          </>
        )}

        <label htmlFor="speech-text">文本</label>
        <textarea id="speech-text" data-sensitive="true" required value={text} onChange={event => setText(event.target.value)} />
        {asyncMode ? (
          <>
            <small>
              输入方式：直接文本；
              <span data-speech-async-char-count>{countedCharacters}</span> / <span data-speech-async-limit>{asyncLimit ?? '—'}</span> 计数字符（汉字计 2，其他字符计 1；仅展示，服务端权威）
            </small>
            {overAsyncLimit ? (
              <div className="error" data-speech-async-limit-warning>
                当前 {countedCharacters} / 上限 {asyncLimit} 计数字符，请缩短或手动分段后重新提交；不会截断文本。
              </div>
            ) : null}
          </>
        ) : (
          <small><span data-speech-char-count>{characters}</span>/{TEXT_LIMIT} 字符（Unicode 码点，前后端同一算法）</small>
        )}

        <label htmlFor="speech-speed">语速 speed（0.5–2.0，默认 1.0）</label>
        <input id="speech-speed" type="text" inputMode="decimal" autoComplete="off" placeholder="1.0" value={speed} onChange={event => setSpeed(event.target.value)} />
        <label htmlFor="speech-vol">音量 vol（0.1–10，默认 1.0）</label>
        <input id="speech-vol" type="text" inputMode="decimal" autoComplete="off" placeholder="1.0" value={vol} onChange={event => setVol(event.target.value)} />
        <label htmlFor="speech-pitch">音调 pitch（-12–12，默认 0）</label>
        <input id="speech-pitch" type="text" inputMode="numeric" autoComplete="off" placeholder="0" value={pitch} onChange={event => setPitch(event.target.value)} />
        <small>{asyncMode ? '后台模式提交后由服务端持久推进，离开页面或刷新后仍可查；原文不保存，任务完成后可在保留期内试听与下载。' : '输出格式固定为 MP3；第一段音频到达即开始播放，停止会立即静音并尽力取消上游。'}</small>

        {formError ? <div className="error" data-speech-form-error>{formError}</div> : null}
        <div className="actions">
          <button
            type="submit"
            className="primary"
            data-speech-submit={asyncMode ? undefined : '1'}
            data-speech-async-submit={asyncMode ? '1' : undefined}
            data-speech-busy={busy ? '1' : '0'}
            disabled={busy || !priced || !availableKeys.length || (voiceSource === 'cloned' ? !clonedVoices?.length : voiceSource === 'designed' ? !designSelection?.voice_id || designSelection.valid === false : !voices?.length) || (asyncMode ? phase === 'preparing' : phase === 'preparing' || streaming || phase === 'stopping')}
          >
            {asyncMode ? '提交后台长文本配音' : '生成并朗读'}
          </button>
        </div>
      </form>

      {asyncMode && asyncTask ? (
        <div className="card" data-speech-async-result data-speech-async-task data-speech-async-task-id={asyncTask.request_id} data-speech-async-state={asyncTask.state}>
          <h2>本次后台提交</h2>
          <dl>
            <dt>状态</dt><dd data-speech-async-state-text>{asyncStateText(asyncTask.state)}</dd>
            <dt>Request ID</dt><dd>{asyncTask.request_id}</dd>
            <dt>计数字符</dt><dd>{`${asyncTask.text_characters} / 上限 ${asyncTask.character_limit}`}</dd>
            <dt>字符用量</dt><dd>{asyncTask.usage_characters ?? '未知（待上游回执）'}</dd>
            <dt>平台费用</dt><dd>{asyncTask.fee_micro_usd === null || asyncTask.fee_micro_usd === undefined ? '未知（待上游回执）' : money(asyncTask.fee_micro_usd)}</dd>
          </dl>
          {asyncTask.state === 'submit_unknown' ? (
            <div className="error">提交结果未知：可能已受理、可能已产生费用；产品没有自动重试。请刷新任务列表确认，不要直接重复提交。</div>
          ) : asyncTask.state === 'failed' ? (
            <div className="error">提交失败；原文不保存，请修改输入后以新的操作标识重新提交。</div>
          ) : null}
          <div className="actions">
            <button type="button" onClick={() => void openAsyncDetail(asyncTask.request_id)}>查看任务详情</button>
            <button type="button" onClick={() => openLog(asyncTask.request_id)}>在调用日志核对</button>
          </div>
        </div>
      ) : null}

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

      {asyncMode ? <SpeechAsyncTaskList tenant={c.tenant} refreshToken={asyncRefresh} onLog={openLog} /> : null}
    </section>
  );
}
