import { useCallback, useEffect, useRef, useState } from 'react';
import { useConsole } from '../shared/context';
import { usePageReadback } from '../shared/pageReadback';
import { errorMessage } from '../shared/errors';
import { COPY } from '../shared/copy';
import { AsyncBody } from '../shared/ui';
import { list } from '../shared/format';

// 视频任务页（issue #153）：提交表单 + 任务列表 + 详情抽屉。提交走管理端
// 视频 API（Idempotency-Key 防重、先落意图再调供应商）；列表在存在非终态行
// 时按 10 秒节拍轮询刷新，服务端 worker 负责真实状态推进。费用没有已核验
// 来源，恒显示「未知」，供应商实报秒数如实展示（R8）。

const DURATION_MIN = 4;
const DURATION_MAX = 15;
const IMAGE_MAX_BYTES = 30 * 1024 * 1024;

// 厂商化输入契约（与 internal/relay/video_policy.go 的同名冻结值对应；
// 服务端仍是最终边界）。MiniMax 保持既有 v2 参数，Seedance 使用方舟
// Seedance 2.0 的分辨率与比例枚举。
const providers = ['minimax', 'seedance'] as const;
type Provider = typeof providers[number];
const providerLabels: Record<string, string> = { minimax: 'MiniMax', seedance: 'Seedance（方舟）' };
const promptLimits: Record<Provider, number> = { minimax: 7000, seedance: 12000 };
const resolutionOptions: Record<Provider, string[]> = {
  minimax: ['480P', '768P', '2K'],
  seedance: ['480p', '720p', '1080p', '4k'],
};
const seedanceRatios = ['16:9', '4:3', '1:1', '3:4', '9:16', '21:9', 'adaptive'];
const imageHints: Record<Provider, string> = {
  minimax: '支持 JPEG/PNG/WebP，≤30MiB，单边 256–5760px，宽高比 0.4–2.5。',
  seedance: '支持 JPEG/PNG/WebP 本地上传，≤30MiB，单边 300–6000px，宽高比 0.4–2.5；Ark 支持的 BMP/TIFF/GIF/HEIC/HEIF 不在本地上传范围。',
};

function providerLabel(provider: string): string {
  return providerLabels[provider] ?? `未知（${provider}）`;
}

function isProvider(value: string): value is Provider {
  return (providers as readonly string[]).includes(value);
}

interface VideoModel {
  alias: string;
  provider: Provider;
}

// 任务状态与输入类型的中文映射；未知值保留原码供诊断（与 enumLabel 同约定）。
const taskStates: Record<string, string> = {
  creating: '提交中',
  create_unknown: '提交结果未知',
  queued: '排队中',
  running: '处理中',
  succeeded: '成功',
  failed: '失败',
  cancelled: '已取消（供应商侧）',
};
const taskModes: Record<string, string> = { text_to_video: '文生视频', first_frame: '首帧图生视频' };
const artifactStates: Record<string, string> = { none: '无', pending: '获取中', ready: '可预览/下载', unavailable: '已无法取回' };

// 供应商失败码 → 纠正方向（AC-6.2）。原因文本来自共享词典 errorMessage。
const corrections: Record<string, string> = {
  video_content_rejected: '请修改提示词或更换图片后重新提交。',
  provider_balance_insufficient: '请联系运营者处理上游账户余额。',
  provider_auth_failed: '请检查上游凭据配置。',
  provider_rate_limited: '请稍后重试。',
  provider_invalid_params: '请按提示修正参数后重新提交。',
  provider_model_unavailable: '请检查上游凭据，或确认该账号已开通并获权使用所选模型。',
  provider_task_expired: '供应商任务已超时；请修改输入后以新的操作标识重新提交。',
  provider_error: '可查看详情中的原始原因；确认后可纠正并重新提交。',
};

function taskStateLabel(state: string): string {
  return taskStates[state] ?? `未知（${state}）`;
}

function artifactReady(task: any): boolean {
  return task?.artifact_state === 'ready';
}

// 用量按任务绑定的厂商单位展示，不做秒与 token 的换算（R6）。
function usageLabel(task: any): string {
  if (task?.provider === 'seedance') return task?.usage_tokens != null ? `${task.usage_tokens} token` : '未知';
  if (task?.usage_seconds != null) return `${task.usage_seconds} 秒`;
  if (task?.usage_tokens != null) return `${task.usage_tokens} token`;
  return '未知';
}

// VideoArtifactPreview renders the shared preview/download actions for a ready
// artifact. Preview assigns the same-origin authorized artifact URL to the
// media element (the console CSP allows `'self'`, not `blob:`); the server
// still checks the session and tenant scope on every media request. Props are
// injected so the detail host tests need no extra context provider.
function VideoArtifactPreview({ previewUrl, downloadName, onDownload, notice }: {
  previewUrl: string;
  downloadName: string;
  onDownload: () => Promise<Blob>;
  notice: (text: string) => void;
}) {
  const player = useRef<HTMLVideoElement | null>(null);
  const [source, setSource] = useState('');

  // Closing the detail (or switching to another task via the parent key)
  // unmounts this component: stop playback and drop the media source so the
  // browser cancels the artifact request. There is no object URL to revoke.
  useEffect(() => () => {
    const element = player.current;
    if (!element) return;
    try {
      element.pause();
    } catch {
      // jsdom or policy may refuse pause; the source is still removed.
    }
    element.removeAttribute('src');
    try {
      element.load();
    } catch {
      // Environments without media loading ignore it.
    }
  }, []);

  return (
    <>
      <div className="actions">
        <button type="button" className="primary" data-video-preview onClick={() => setSource(previewUrl)}>
          预览
        </button>
        <button
          type="button"
          data-video-download
          onClick={() => {
            onDownload().then(blob => {
              const address = URL.createObjectURL(blob);
              const anchor = document.createElement('a');
              anchor.href = address;
              anchor.download = downloadName;
              anchor.click();
              window.setTimeout(() => URL.revokeObjectURL(address), 1000);
            }).catch(error => notice(`下载失败：${error instanceof Error ? error.message : String(error)}`));
          }}
        >
          下载视频
        </button>
      </div>
      <video
        id="video-artifact-player"
        ref={player}
        controls
        hidden={!source}
        src={source || undefined}
        onError={() => {
          // A media element cannot read the 401/404/409 JSON body; report an
          // actionable message and never fake a successful preview.
          setSource('');
          notice('预览不可用：成品可能已失效或会话已过期，请刷新任务详情后重试。');
        }}
      />
    </>
  );
}

const terminalStates = new Set(['succeeded', 'failed', 'cancelled']);

function needsPolling(values: any[]): boolean {
  return values.some(task => !terminalStates.has(task?.state) || (task?.state === 'succeeded' && task?.artifact_state === 'pending'));
}

interface ImageSelection {
  id: string;
  width: number;
  height: number;
  bytes: number;
  name: string;
}

export function VideosPage() {
  const c = useConsole();
  const [models, setModels] = useState<VideoModel[] | null>(null);
  const [unavailableVideo, setUnavailableVideo] = useState(0);
  const [catalogError, setCatalogError] = useState('');
  const [catalogNonce, setCatalogNonce] = useState(0);
  const [provider, setProvider] = useState<Provider>('minimax');
  const [alias, setAlias] = useState('');
  const [prompt, setPrompt] = useState('');
  const [duration, setDuration] = useState('');
  const [resolution, setResolution] = useState('');
  const [ratio, setRatio] = useState('');
  const [audio, setAudio] = useState('');
  const [image, setImage] = useState<ImageSelection | null>(null);
  const [imageBusy, setImageBusy] = useState(false);
  const [formError, setFormError] = useState('');
  const [busy, setBusy] = useState(false);
  const busyRef = useRef(false);
  // Same-content resubmission replays the SAME operation id, so a repeated
  // click of an unchanged form can never create a second provider task
  // (AC-4.3); any change detaches it and the next submit is a new operation.
  const submitted = useRef<{ operation: string; fingerprint: string; taskId: string } | null>(null);
  const [tasks, setTasks] = useState<any[] | null>(null);
  const [listError, setListError] = useState('');
  const [schemaRequired, setSchemaRequired] = useState(false);
  const nonce = useRef(0);

  // The page's primary reads are the catalog and the task list; the shell's
  // acknowledged-write readback waits for both and reports a real failure.
  usePageReadback(models === null || tasks === null, catalogError ? new Error(catalogError) : listError ? new Error(listError) : null);

  const fingerprint = () => JSON.stringify({ provider, alias, prompt, duration, resolution, ratio, audio, image: image?.id ?? '' });

  useEffect(() => {
    let alive = true;
    setCatalogError('');
    c.collection(c.scoped(c.user.platform ? 'catalog?include_ungranted=true' : 'catalog'))
      .then((values: any[]) => {
        if (!alive) return;
        // A video route is selectable only when the catalog projects a
        // provider: mixed or misconfigured routes project the empty provider
        // and are shown as unavailable rather than silently offered (AC-1.3).
        const list: VideoModel[] = values
          .filter(entry => entry.enabled && entry.kind === 'video' && isProvider(entry.provider))
          .map(entry => ({ alias: entry.alias as string, provider: entry.provider as Provider }));
        setModels(list);
        setUnavailableVideo(values.filter(entry => entry.enabled && entry.kind === 'video' && !isProvider(entry.provider)).length);
        const selected = list.find(entry => entry.alias === alias) ?? list[0];
        if (selected) {
          setProvider(selected.provider);
          setAlias(selected.alias);
        }
      })
      .catch(error => {
        if (!alive) return;
        if ((error as any)?.code === 'storage_schema_required') setSchemaRequired(true);
        setCatalogError(error instanceof Error ? error.message : String(error));
      });
    return () => {
      alive = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [catalogNonce]);

  const readList = useCallback(async () => {
    const id = ++nonce.current;
    try {
      const values = await c.api.request(c.scoped('video-tasks?limit=100'));
      if (id !== nonce.current) return;
      setListError('');
      setTasks(list(values));
    } catch (error) {
      if (id !== nonce.current) return;
      if ((error as any)?.code === 'storage_schema_required') setSchemaRequired(true);
      setListError(error instanceof Error ? error.message : String(error));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    void readList();
  }, [readList]);

  // 10-second list polling only while the server still has live rows; the
  // timer is cleaned up with the page scope (design §5.2).
  useEffect(() => {
    if (!tasks || !needsPolling(tasks)) return;
    const timer = window.setInterval(() => void readList(), 10000);
    return () => window.clearInterval(timer);
  }, [tasks, readList]);

  const providerModels = (models ?? []).filter(entry => entry.provider === provider);
  const availableProviders = providers.filter(candidate => (models ?? []).some(entry => entry.provider === candidate));
  const promptLimit = promptLimits[provider];
  const resolutions = resolutionOptions[provider];

  // Switching the provider resets provider-specific values so an invalid
  // MiniMax/Seedance parameter can never be submitted to the other (AC-1.2).
  // Prompt and first-frame stay; submit re-validates the image against the
  // newly selected provider (R4).
  const changeProvider = (next: Provider) => {
    setProvider(next);
    const first = (models ?? []).find(entry => entry.provider === next);
    setAlias(first?.alias ?? '');
    setDuration('');
    setResolution('');
    setRatio('');
    setAudio('');
    setFormError('');
  };

  const pickImage = async (file: File | null) => {
    setFormError('');
    if (!file) return;
    // 客户端预检只保证可读性与明显越界，服务端是最终边界（AC-3.1）。
    if (!['image/jpeg', 'image/png', 'image/webp'].includes(file.type)) {
      setFormError('图片格式无效：仅支持 JPEG、PNG、WebP');
      return;
    }
    if (file.size > IMAGE_MAX_BYTES) {
      setFormError('图片超过 30MiB 上限');
      return;
    }
    if (file.size < 1) {
      setFormError('图片内容为空');
      return;
    }
    setImageBusy(true);
    try {
      const form = new FormData();
      form.append('image', file);
      const uploaded = await c.api.upload(c.scoped(`video-images?provider=${provider}`), form);
      setImage({ id: uploaded.id, width: uploaded.width, height: uploaded.height, bytes: uploaded.bytes, name: file.name });
    } catch (error) {
      setFormError(`上传失败：${error instanceof Error ? error.message : String(error)}`);
    } finally {
      setImageBusy(false);
    }
  };

  const submit = async () => {
    if (busyRef.current) return;
    setFormError('');
    // 本地校验不通过不发起提交，也就不触达供应商（AC-2.1）。
    if (!alias) return setFormError('请先选择视频模型');
    if (!prompt.trim()) return setFormError('请输入提示词');
    if ([...prompt].length > promptLimit) return setFormError(`提示词超过 ${promptLimit} 字符上限`);
    let durationValue: number | undefined;
    if (duration.trim() !== '') {
      if (!/^\d+$/.test(duration.trim())) return setFormError('时长必须是 4–15 的整数秒');
      durationValue = Number(duration.trim());
      if (durationValue < DURATION_MIN || durationValue > DURATION_MAX) return setFormError('时长必须是 4–15 的整数秒');
    }
    if (provider === 'seedance') {
      if (ratio.trim() !== '' && !seedanceRatios.includes(ratio.trim())) return setFormError('宽高比需从 Seedance 支持的比例中选择');
    } else if (ratio.trim() !== '') {
      const parts = ratio.trim().split(':');
      if (parts.length !== 2 || !parts.every(part => /^\d+$/.test(part) && Number(part) > 0)) return setFormError('宽高比需为 W:H 格式，例如 16:9');
    }
    busyRef.current = true;
    setBusy(true);
    const current = fingerprint();
    const same = submitted.current?.fingerprint === current;
    const operation = same ? submitted.current!.operation : crypto.randomUUID();
    try {
      const task = await c.api.request(c.scoped('video-tasks'), 'POST', {
        alias,
        prompt,
        ...(durationValue !== undefined ? { duration: durationValue } : {}),
        ...(resolution ? { resolution } : {}),
        ...(ratio.trim() ? { ratio: ratio.trim() } : {}),
        ...(audio !== '' ? { generate_audio: audio === 'true' } : {}),
        ...(image ? { image_id: image.id } : {}),
      }, operation);
      submitted.current = { operation, fingerprint: current, taskId: task.id };
      c.notice(`已提交视频任务 ${task.id}；${COPY.operationReference(operation)}`);
      await readList();
    } catch (error) {
      if (!(error instanceof Error && error.name === 'StaleScopeError')) {
        setFormError(`提交失败：${error instanceof Error ? error.message : String(error)}`);
      }
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  };

  const readbackOperation = async (operation: string) => {
    try {
      const value = await c.api.request(`operations/${encodeURIComponent(operation)}`);
      c.notice(`安全读回：操作 ${operation} 已对应任务 ${value.object_id}，无需重复提交。`);
      await readList();
    } catch (error) {
      c.notice(`读回失败，结果仍未知。请保留操作标识并稍后重试读回：${error instanceof Error ? error.message : String(error)}`);
    }
  };

  const openDetail = async (task: any) => {
    let current = task;
    const render = (value: any) => (
      <div className="video-detail">
        <dl>
          <dt>任务标识</dt><dd>{value.id}</dd>
          <dt>当前状态</dt><dd data-video-detail-state>{taskStateLabel(value.state)}</dd>
          <dt>输入类型</dt><dd>{taskModes[value.mode] ?? value.mode}</dd>
          <dt>厂商</dt><dd data-video-provider>{providerLabel(value.provider)}</dd>
          <dt>模型</dt><dd>{value.alias}</dd>
          <dt>实际远端模型</dt><dd>{value.provider_model || '未知'}</dd>
          <dt>提示词</dt><dd className="video-prompt">{value.prompt || '未知'}</dd>
          {value.image_id ? <><dt>首帧图片</dt><dd>{value.image_id}</dd></> : null}
          <dt>厂商任务 ID</dt><dd>{value.provider_task_id || '未知'}</dd>
          <dt>厂商原始状态</dt><dd>{value.provider_state || '未知'}</dd>
          <dt>费用</dt><dd data-video-fee>未知</dd>
          <dt>用量</dt><dd>{usageLabel(value)}</dd>
          <dt>产物</dt><dd>{artifactStates[value.artifact_state] ?? value.artifact_state}</dd>
          <dt>最近状态变更</dt><dd>{value.state_changed_at || '未知'}</dd>
          <dt>操作标识</dt><dd>{value.operation || '未知'}</dd>
          {value.query_expired ? <><dt>查询窗口</dt><dd className="error">已超出供应商查询窗口，无法再查询；以下为最后已知状态。</dd></> : null}
          {value.last_poll_error ? <><dt>最近查询异常</dt><dd className="error">{value.last_poll_error}</dd></> : null}
          {value.provider_message ? <><dt>供应商原因</dt><dd>{value.provider_message}</dd></> : null}
          {value.state === 'failed' && value.error_code ? (
            <>
              <dt>失败原因</dt><dd className="error">{errorMessage(value.error_code)}</dd>
              <dt>纠正方向</dt><dd>{corrections[value.error_code] ?? '查看失败原因后可纠正并重新提交（新提交产生新操作标识）。'}</dd>
            </>
          ) : null}
          {value.state === 'create_unknown' ? (
            <>
              <dt className="error">提交结果未知</dt>
              <dd>供应商创建调用未确认完成（网络超时或服务重启）。同一操作标识可通过安全读回确认，不会重复创建；如需继续，请发起新提交（产生新操作标识，界面不会自动重试）。</dd>
            </>
          ) : null}
        </dl>
        {artifactReady(value) ? (
          <VideoArtifactPreview
            key={value.id}
            previewUrl={c.api.url(c.scoped(`video-tasks/${encodeURIComponent(value.id)}/artifact`))}
            downloadName={`${value.alias}-${String(value.id).slice(0, 8)}.mp4`}
            onDownload={() => c.api.download(c.scoped(`video-tasks/${encodeURIComponent(value.id)}/artifact?download=1`))}
            notice={c.notice}
          />
        ) : null}
      </div>
    );
    const refresh = async () => {
      try {
        current = await c.api.request(c.scoped(`video-tasks/${encodeURIComponent(current.id)}`));
        c.detail(`任务详情 · ${current.id}`, render(current), [
          { label: '刷新详情', onClick: refresh },
          ...(current.state === 'create_unknown' && current.operation ? [{ label: '安全读回操作', onClick: () => readbackOperation(current.operation) }] : []),
          ...(current.state === 'failed' ? [{ label: '按此任务重新填写', onClick: () => refill(current) }] : []),
        ]);
      } catch (error) {
        c.notice(`刷新详情失败：${error instanceof Error ? error.message : String(error)}`);
      }
    };
    c.detail(`任务详情 · ${current.id}`, render(current), [
      { label: '刷新详情', onClick: refresh },
      ...(current.state === 'create_unknown' && current.operation ? [{ label: '安全读回操作', onClick: () => readbackOperation(current.operation) }] : []),
      ...(current.state === 'failed' ? [{ label: '按此任务重新填写', onClick: () => refill(current) }] : []),
    ]);
  };

  // 纠正路径：失败任务回填表单。列表行不携带提示词（R9），回填先经授权
  // GET 读取任务详情再落表单；回填后指纹变化，下一次提交必然是新操作
  // 标识（AC-6.2「纠正后重新提交是合法路径且产生新操作标识」）。
  const refill = async (task: any) => {
    c.closeDetail();
    let full = task;
    try {
      full = await c.api.request(c.scoped(`video-tasks/${encodeURIComponent(task.id)}`));
    } catch {
      // 详情读取失败时按行内已知信息回填，提示词留空可手填。
    }
    const matched = models?.find(entry => entry.alias === full.alias);
    if (matched) {
      setProvider(matched.provider);
      setAlias(matched.alias);
    }
    setPrompt(full.prompt ?? '');
    const params = safeParams(full.params);
    setDuration(params.duration !== undefined ? String(params.duration) : '');
    setResolution(params.resolution ?? '');
    setRatio(params.ratio ?? '');
    setAudio(params.generate_audio === undefined ? '' : String(params.generate_audio));
    submitted.current = null;
    setFormError('已按失败任务回填表单；修改后提交将产生新操作标识。');
  };

  const columns = [
    { label: '时间', render: (task: any) => task.created_at ?? '未知' },
    { label: '厂商', render: (task: any) => <span data-video-provider>{providerLabel(task.provider)}</span> },
    { label: '模型', render: (task: any) => task.alias },
    { label: '输入类型', render: (task: any) => taskModes[task.mode] ?? task.mode },
    { label: '状态', render: (task: any) => <span data-video-state={task.state}>{taskStateLabel(task.state)}</span> },
    { label: '费用', render: () => <span data-video-fee>未知</span> },
    { label: '用量', render: (task: any) => <span data-video-usage>{usageLabel(task)}</span> },
    { label: '详情', render: (task: any) => <button type="button" onClick={() => void openDetail(task)}>查看</button> },
  ];

  return (
    <section>
      {schemaRequired ? <div className="error">当前存储版本较低：视频任务需要先按部署契约显式升级存储（升级后本页可用）。</div> : null}
      <form
        id="video-form"
        className="card"
        onSubmit={event => {
          event.preventDefault();
          void submit();
        }}
      >
        <label htmlFor="video-provider">厂商</label>
        <select id="video-provider" value={provider} onChange={event => changeProvider(event.target.value as Provider)} disabled={!availableProviders.length}>
          {availableProviders.length === 0 ? (
            <option value={provider}>{providerLabel(provider)}</option>
          ) : (
            availableProviders.map(option => <option key={option} value={option}>{providerLabel(option)}</option>)
          )}
        </select>
        <small>{models?.length ? `当前厂商：${providerLabel(provider)}；切换厂商会清空该厂商专属参数。` : ''}</small>
        <label htmlFor="video-model">视频模型</label>
        <select id="video-model" required value={alias} onChange={event => setAlias(event.target.value)} disabled={!providerModels.length}>
          {models === null ? (
            catalogError ? <option value="">目录读取失败</option> : <option value="">正在读取模型目录…</option>
          ) : providerModels.length === 0 ? (
            <option value="">待配置：当前厂商尚无你获准的视频模型</option>
          ) : (
            providerModels.map(option => <option key={option.alias} value={option.alias}>{option.alias}</option>)
          )}
        </select>
        <small>{catalogError ? `读取模型目录失败：${catalogError}` : providerModels.length ? '仅显示当前范围目录中启用、已获准且厂商明确的视频模型。' : models === null ? '' : '待配置：请先在模型托管中创建 kind=video 模型、为其配置可用厂商并授权本租户。'}</small>
        {unavailableVideo > 0 ? <small className="error">有 {unavailableVideo} 个视频模型因厂商混配、未配置或远端模型不符合固定值而不可选；请在模型托管中修正后再试。</small> : null}
        {catalogError ? <button type="button" onClick={() => setCatalogNonce(value => value + 1)}>重新读取目录</button> : null}
        <label htmlFor="video-prompt">提示词</label>
        <textarea id="video-prompt" data-sensitive="true" required value={prompt} onChange={event => setPrompt(event.target.value)} />
        <small>{[...prompt].length}/{promptLimit} 字符（传输上限）{provider === 'seedance' ? '；官方建议约 500 汉字 / 1000 英文词（建议值，不作为硬拒绝）' : ''}</small>
        <label htmlFor="video-image">首帧图片（可选；留空为文生视频）</label>
        <input id="video-image" type="file" accept="image/jpeg,image/png,image/webp" disabled={imageBusy} onChange={event => { void pickImage(event.target.files?.[0] ?? null); }} />
        <small>{imageBusy ? '正在上传首帧图片…' : image ? `已上传首帧 ${image.id.slice(0, 10)}…（${image.width}×${image.height}，${image.bytes} 字节）` : imageHints[provider]}</small>
        {image ? <button type="button" onClick={() => setImage(null)}>移除首帧图片</button> : null}
        <label htmlFor="video-duration">时长秒（4–15，可留空）</label>
        <input id="video-duration" type="text" inputMode="numeric" autoComplete="off" value={duration} onChange={event => setDuration(event.target.value)} />
        <label htmlFor="video-resolution">分辨率（可留空）</label>
        <select id="video-resolution" value={resolution} onChange={event => setResolution(event.target.value)}>
          <option value="">随供应商默认</option>
          {resolutions.map(option => <option key={option} value={option}>{option}</option>)}
        </select>
        {provider === 'seedance' ? (
          <>
            <label htmlFor="video-ratio">宽高比（可留空）</label>
            <select id="video-ratio" value={ratio} onChange={event => setRatio(event.target.value)}>
              <option value="">随供应商默认（adaptive）</option>
              {seedanceRatios.map(option => <option key={option} value={option}>{option}</option>)}
            </select>
          </>
        ) : (
          <>
            <label htmlFor="video-ratio">宽高比 W:H（可留空）</label>
            <input id="video-ratio" type="text" autoComplete="off" placeholder="16:9" value={ratio} onChange={event => setRatio(event.target.value)} />
          </>
        )}
        <label htmlFor="video-audio">生成音频</label>
        <select id="video-audio" value={audio} onChange={event => setAudio(event.target.value)}>
          <option value="">随供应商默认</option>
          <option value="true">开启</option>
          <option value="false">关闭</option>
        </select>
        {formError ? <div className="error" data-video-form-error>{formError}</div> : null}
        <div className="actions">
          <button type="submit" className="primary" data-video-submit data-video-busy={busy ? '1' : '0'} data-video-image-busy={imageBusy ? '1' : '0'} disabled={busy || imageBusy || !providerModels.length}>提交视频任务</button>
        </div>
      </form>
      <h2>任务列表</h2>
      <AsyncBody state={{ data: tasks ?? undefined, error: listError ? new Error(listError) : undefined, loading: tasks === null, retry: () => { setTasks(null); void readList(); } }}>
        {(values: any[]) => (
          values.length === 0 ? (
            <div className="empty">当前范围暂无数据</div>
          ) : (
            <div className="table-wrap" tabIndex={0} role="region" aria-label="视频任务列表，可横向滚动查看完整列">
              <table>
                <thead>
                  <tr>{columns.map(column => <th key={column.label}>{column.label}</th>)}</tr>
                </thead>
                <tbody>
                  {values.map(task => (
                    <tr key={task.id} data-video-task-id={task.id}>
                      {columns.map(column => <td key={column.label}>{column.render(task) ?? '未知'}</td>)}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )
        )}
      </AsyncBody>
    </section>
  );
}

function safeParams(raw: unknown): any {
  if (typeof raw !== 'string' || !raw) return {};
  try {
    return JSON.parse(raw);
  } catch {
    return {};
  }
}
