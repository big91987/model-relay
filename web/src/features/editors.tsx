import { useState } from 'react';
import { useConsole, type ConsoleContextValue, type EditorConfig, type FieldSpec } from '../shared/context';
import { isStale } from '../shared/errors';
import { money, list, enumLabel } from '../shared/format';
import { ActionButton, LimitSummary } from '../shared/ui';

// editorAction opens an editor whose dependency read may fail. A failed read is
// reported and never presented as a saved draft; a stale scope stays silent.
export function editorAction(c: ConsoleContextValue, open: () => Promise<void>): Promise<void> {
  return open().catch(error => {
    if (isStale(error)) return;
    c.notice(`读取编辑依赖失败：${error instanceof Error ? error.message : String(error)}`);
  });
}

export function serviceEditor(c: ConsoleContextValue, service?: any): void {
  c.edit({
    title: service ? '编辑服务' : '接入供应商 / 已有自托管服务',
    fields: [
      { name: 'name', label: '服务名称', required: true, value: service?.name },
      {
        name: 'source_kind',
        label: '来源类型',
        options: [
          { value: 'provider', label: '供应商API' },
          { value: 'self_hosted', label: '已有自托管推理端点' },
          { value: 'unspecified', label: '历史来源待确认' },
        ],
        value: service?.source_kind ?? 'provider',
      },
      {
        name: 'provider',
        label: '视频生成协议',
        options: [
          { value: 'minimax', label: 'MiniMax v2' },
          { value: 'seedance', label: 'Seedance 2.0（方舟）' },
        ],
        value: service?.provider ?? 'minimax',
        help: '一个服务的地址与凭据只对应一种视频协议。改动只影响新提交，既有任务保留提交时的厂商绑定。',
      },
      { name: 'url', label: '兼容API基础地址', required: true, value: service?.url, help: '例如https://provider.example/v1；私网必须由运营者显式允许。' },
      { name: 'token', label: '上游凭据（编辑留空保留同地址原值）', type: 'password', sensitive: true },
      { name: 'enabled', label: '启用', type: 'checkbox', value: service?.enabled ?? true },
    ],
    submit: values =>
      c.api.request(`upstreams${service ? `/${service.id}` : ''}`, service ? 'PATCH' : 'POST', {
        ...values,
        ...(service ? { expected_revision: service.revision } : {}),
      }),
  });
}

export async function modelEditor(c: ConsoleContextValue, model?: any): Promise<void> {
  const services = await c.collection('upstreams');
  const first = model?.candidates?.[0];
  c.edit({
    title: model ? '编辑模型路由' : '发布公共模型',
    fields: [
      { name: 'alias', label: '公共模型名', value: model?.alias, required: true },
      {
        name: 'kind',
        label: '能力类型',
        options: [
          { value: 'chat', label: '对话（chat）' },
          { value: 'embeddings', label: '文本向量（embeddings）' },
          { value: 'video', label: '视频生成（video）' },
          { value: 'speech', label: '语音合成（speech）' },
        ],
        value: model?.kind ?? 'chat',
        help: 'chat/embeddings 经网关端点调用；video 仅在视频任务页、speech 仅在语音合成页经管理 API 提交，网关调用会被能力错配拒绝。',
      },
      {
        name: 'routing_strategy',
        label: '路由策略',
        options: [
          { value: 'weighted', label: '权重（默认）' },
          { value: 'low_latency', label: '低延迟优先' },
        ],
        value: model?.routing_strategy ?? 'weighted',
        help: '普通：响应体首字节；SSE：首个有效输出增量，非首token。每5次选择1次轮换探索（正常收费）；样本自测量起60秒有效，重启重新学习。低延迟策略仅在未知时回退权重。',
      },
      {
        name: 'upstream',
        label: '服务',
        options: services.map(service => ({ value: String(service.id), label: service.name })),
        value: String(first?.upstream_id ?? services[0]?.id ?? ''),
      },
      { name: 'remote', label: '远端模型名', value: first?.remote_model, required: true, help: '视频模型的所有候选必须属于同一厂商；Seedance 厂商的远端模型必须精确为 doubao-seedance-2-0-260128。' },
      { name: 'priority', label: '首候选优先级（越大越优先）', type: 'number', min: 0, max: 100, value: first?.priority ?? 0 },
      { name: 'weight', label: '首候选权重', type: 'number', min: 1, max: 100, value: first?.weight ?? 1 },
      { name: 'candidate_enabled', label: '首候选启用', type: 'checkbox', value: first?.enabled ?? true },
      {
        name: 'routes',
        label: '额外路由候选（每行 服务ID,远端模型名,优先级,权重,启用true/false）',
        type: 'textarea',
        value: (model?.candidates ?? []).slice(1).map((candidate: any) => `${candidate.upstream_id},${candidate.remote_model},${candidate.priority},${candidate.weight},${candidate.enabled}`).join('\n'),
        help: '最多100个候选；同一次调用最多3次尝试。',
      },
      { name: 'enabled', label: '启用', type: 'checkbox', value: model?.enabled ?? true },
    ],
    submit: values => {
      const candidates = [
        {
          upstream_id: Number(values.upstream),
          remote_model: values.remote,
          priority: Number(values.priority),
          weight: Number(values.weight),
          enabled: values.candidate_enabled,
        },
        ...String(values.routes)
          .split('\n')
          .filter(Boolean)
          .map(line => {
            const fields = line.split(',');
            return {
              upstream_id: Number(fields[0]),
              remote_model: fields[1],
              priority: Number(fields[2]),
              weight: Number(fields[3]),
              enabled: fields[4] !== 'false',
            };
          }),
      ];
      return c.api.request(`models${model ? `/${encodeURIComponent(model.alias)}` : ''}`, model ? 'PATCH' : 'POST', {
        ...(model ? { expected_revision: model.revision } : { alias: values.alias }),
        kind: values.kind,
        enabled: values.enabled,
        routing_strategy: values.routing_strategy,
        candidates,
      });
    },
  });
}

// speechAsyncEditor reads the current per-model capability row, then writes the
// explicit switch and counted limit. Revision conflicts are surfaced by the
// shared editor error path.
export async function speechAsyncEditor(c: ConsoleContextValue, alias: string): Promise<void> {
  const current = await c.api.request(`models/${encodeURIComponent(alias)}/speech-async`);
  c.edit({
    title: `长文本配音配置 · ${alias}`,
    fields: [
      { name: 'enabled', label: '开启后台长文本配音', type: 'checkbox', value: current.enabled === true },
      {
        name: 'character_limit',
        label: '计数字符上限（汉字计 2，其他计 1）',
        type: 'number',
        min: 1,
        max: 1000000,
        value: current.character_limit ?? 100000,
        help: '开启时必须显式设置；超限提交由服务端拒绝，不会截断。公开的 100000 只是表单初值，以当前账号/模型的正式限制与回执为准。',
      },
    ],
    submit: values => {
      const body: Record<string, any> = { enabled: values.enabled, expected_revision: current.revision };
      if (values.enabled) body.character_limit = Number(values.character_limit);
      return c.api.request(`models/${encodeURIComponent(alias)}/speech-async`, 'PUT', body);
    },
  });
}

// speechCloneEditor reads the per-model clone capability and candidate
// declarations, then writes the switch, optional per-voice price and the
// explicitly operator-verified candidates.
export async function speechCloneEditor(c: ConsoleContextValue, alias: string): Promise<void> {
  const current = await c.api.request(`models/${encodeURIComponent(alias)}/speech-clone`);
  if (current.kind !== 'speech') {
    c.notice('仅语音（speech）模型支持声音复刻配置');
    return;
  }
  const candidates = (current.candidates ?? []).filter((row: any) => row.route_enabled);
  c.edit({
    title: `音色复刻配置 · ${alias}`,
    fields: [
      { name: 'enabled', label: '开启声音复刻', type: 'checkbox', value: current.enabled === true },
      {
        name: 'voice_price_micro_usd',
        label: '每音色复刻单价（微美元，留空表示未配置，0 表示显式免费）',
        type: 'text',
        value: current.voice_price_micro_usd ?? '',
        help: '只有厂商明确回执或此处配置了单价时才展示费用；两者都没有时显示未知/待确认。',
      },
      {
        name: 'candidates',
        label: '已用真实账号/合同核对支持复刻的候选',
        multiple: true,
        options: candidates.map((row: any) => ({ value: String(row.upstream_id), label: `${row.name || '上游'} #${row.upstream_id} · ${row.remote_model}` })),
        value: (current.candidates ?? []).filter((row: any) => row.enabled).map((row: any) => String(row.upstream_id)),
        help: '勾选是运营者的能力声明，不证明账号永久授权；创建只使用勾选候选，失败不切换上游。',
      },
    ],
    submit: values => {
      const raw = String(values.voice_price_micro_usd ?? '').trim();
      return c.api.request(`models/${encodeURIComponent(alias)}/speech-clone`, 'PUT', {
        enabled: values.enabled,
        candidates: (values.candidates ?? []).map((value: string) => Number(value)),
        expected_revision: current.revision,
        voice_price_micro_usd: raw === '' ? null : Number(raw),
      });
    },
  });
}

// speechDesignEditor reads the per-model voice-design capability and candidate
// declarations, then writes the switch, optional per-voice design price and the
// explicitly operator-verified candidates. It is separate from the clone switch.
export async function speechDesignEditor(c: ConsoleContextValue, alias: string): Promise<void> {
  const current = await c.api.request(`models/${encodeURIComponent(alias)}/speech-design`);
  if (current.kind !== 'speech') {
    c.notice('仅语音（speech）模型支持文字设计配置');
    return;
  }
  const candidates = (current.candidates ?? []).filter((row: any) => row.route_enabled);
  c.edit({
    title: `文字设计配置 · ${alias}`,
    fields: [
      { name: 'enabled', label: '开启文字设计音色', type: 'checkbox', value: current.enabled === true },
      {
        name: 'voice_price_micro_usd',
        label: '每音色设计单价（微美元，留空表示未配置，0 表示显式免费）',
        type: 'text',
        value: current.voice_price_micro_usd ?? '',
        help: '试听字符费按厂商回执与字符费率记录；两者都没有时显示未知/待确认，不写 0。',
      },
      {
        name: 'candidates',
        label: '已用真实账号/合同核对支持文字设计的候选',
        multiple: true,
        options: candidates.map((row: any) => ({ value: String(row.upstream_id), label: `${row.name || '上游'} #${row.upstream_id} · ${row.remote_model}` })),
        value: (current.candidates ?? []).filter((row: any) => row.enabled).map((row: any) => String(row.upstream_id)),
        help: '勾选是运营者的能力声明，不证明账号永久授权；设计只使用勾选候选，失败不切换上游。',
      },
    ],
    submit: values => {
      const raw = String(values.voice_price_micro_usd ?? '').trim();
      return c.api.request(`models/${encodeURIComponent(alias)}/speech-design`, 'PUT', {
        enabled: values.enabled,
        candidates: (values.candidates ?? []).map((value: string) => Number(value)),
        expected_revision: current.revision,
        voice_price_micro_usd: raw === '' ? null : Number(raw),
      });
    },
  });
}

export async function grantEditor(c: ConsoleContextValue, alias: string): Promise<void> {
  const existing = await c.collection(`models/${encodeURIComponent(alias)}/tenant-grants`);
  c.edit({
    title: `授权租户 · ${alias}`,
    fields: [
      {
        name: 'tenants',
        label: '允许使用此模型的租户',
        multiple: true,
        options: c.tenants.filter(tenant => tenant.active).map(tenant => ({ value: tenant.id, label: tenant.name })),
        value: list(existing),
      },
    ],
    submit: values => c.api.request(`models/${encodeURIComponent(alias)}/tenant-grants`, 'PUT', values),
  });
}

export function boundEditor(c: ConsoleContextValue, alias: string): void {
  c.edit({
    title: '登记可信收费Token上界',
    fields: [
      { name: 'upstream_id', label: '服务ID', type: 'number', min: 1, required: true },
      { name: 'max_input', label: '供应商可证明最大收费输入Token', type: 'number', min: 1, required: true },
      { name: 'max_output', label: '包括隐藏推理等最大收费输出Token', type: 'number', min: 1, required: true },
      { name: 'evidence', label: '上界依据引用', required: true },
    ],
    submit: values =>
      c.api.request(`models/${encodeURIComponent(alias)}/bounds`, 'PUT', {
        upstream_id: Number(values.upstream_id),
        max_input: Number(values.max_input),
        max_output: Number(values.max_output),
        evidence: values.evidence,
      }),
  });
}

export async function priceEditor(c: ConsoleContextValue, alias: string): Promise<void> {
  const models = await c.collection('models');
  const model = models.find(value => value.alias === alias);
  if (!model) throw new Error('模型已不存在');
  const speech = model.kind === 'speech';
  const fields: FieldSpec[] = model.candidates.length === 1
    ? [
        { name: 'upstream', label: '服务ID', type: 'number', min: 1, required: true, value: model.candidates[0].upstream_id },
        ...(speech
          ? [
              { name: 'cost_character_rate', label: '供应商成本（微美元 / 百万字符）', type: 'number', min: 0, required: true },
              { name: 'tenant_character_rate', label: '租户价格（微美元 / 百万字符）', type: 'number', min: 0, required: true },
            ]
          : ['cost_input_rate', 'cost_output_rate'].map((name, index) => ({
              name,
              label: `${['供应商输入成本', '供应商输出成本'][index]}（微美元 / 百万Token）`,
              type: 'number' as const,
              min: 0,
              required: true,
            }))),
      ]
    : [
        {
          name: 'costs',
          label: speech ? '各候选独立成本（每行 服务ID,字符成本）' : '各候选独立成本（每行 服务ID,输入费率,输出费率）',
          type: 'textarea',
          required: true,
          value: model.candidates.map((value: any) => speech ? `${value.upstream_id},0` : `${value.upstream_id},0,0`).join('\n'),
          help: '必须覆盖全部候选；不会套用其他候选的供应商成本。',
        },
      ];
  if (speech) {
    if (model.candidates.length !== 1) {
      fields.push({ name: 'tenant_character_rate', label: '租户价格（微美元 / 百万字符，全部候选一致）', type: 'number', min: 0, required: true });
    }
  } else {
    fields.push(
      ...['tenant_input_rate', 'tenant_output_rate'].map((name, index) => ({
        name,
        label: `${['租户输入价格', '租户输出价格'][index]}（微美元 / 百万Token）`,
        type: 'number' as const,
        min: 0,
        required: true,
      })),
    );
  }
  fields.push({ name: 'effective', label: 'UTC生效时间（空为当前时间）' });
  c.edit({
    title: `发布测试价格 · ${alias}${speech ? '（字符计费）' : ''}`,
    fields,
    submit: (values, operation) => {
      let prices: any[];
      if (speech) {
        const costs = model.candidates.length === 1
          ? [[values.upstream, values.cost_character_rate]]
          : String(values.costs).split('\n').filter(Boolean).map(line => line.split(','));
        prices = costs.map((parts: any[]) => ({
          upstream_id: Number(parts[0]),
          cost_character_rate: Number(parts[1]),
          tenant_character_rate: Number(values.tenant_character_rate),
        }));
      } else {
        const costs = model.candidates.length === 1
          ? [[values.upstream, values.cost_input_rate, values.cost_output_rate]]
          : String(values.costs).split('\n').filter(Boolean).map(line => line.split(','));
        prices = costs.map((parts: any[]) => ({
          upstream_id: Number(parts[0]),
          cost_input_rate: Number(parts[1]),
          cost_output_rate: Number(parts[2]),
          tenant_input_rate: Number(values.tenant_input_rate),
          tenant_output_rate: Number(values.tenant_output_rate),
        }));
      }
      return c.api.request(`models/${encodeURIComponent(alias)}/prices`, 'POST', { effective_at: values.effective, prices }, operation);
    },
  });
}

export async function keyEditor(c: ConsoleContextValue, key?: any): Promise<void> {
  const models = await c.collection(c.scoped('catalog'));
  const members = c.role() === 'administrator' ? await c.collection(c.tenantPath('members')) : [];
  c.edit({
    title: key ? '编辑应用Key' : '创建应用Key',
    fields: [
      { name: 'name', label: '名称', value: key?.name, required: true },
      { name: 'application', label: '应用', value: key?.application, required: true },
      {
        name: 'models',
        label: '模型授权（可多选）',
        options: list(models).map(model => ({ value: model.alias, label: model.alias })),
        multiple: true,
        value: key?.models ?? [],
      },
      {
        name: 'diagnostics',
        label: '诊断开发者（可多选）',
        options: list(members).filter((member: any) => member.role === 'developer' && member.active).map((member: any) => ({ value: member.id, label: member.account })),
        multiple: true,
        value: key?.diagnostic_members ?? [],
      },
      { name: 'expires', label: 'UTC到期时间（留空为无限）', value: key?.expires_at ?? '', help: 'ISO 8601，例如2027-01-01T00:00:00Z' },
      { name: 'enabled', label: '启用', type: 'checkbox', value: key?.enabled ?? true },
    ],
    submit: (values, operation) =>
      c.api.request(
        c.tenantPath('keys') + (key ? `/${key.id}` : ''),
        key ? 'PATCH' : 'POST',
        {
          name: values.name,
          application: values.application,
          models: values.models,
          diagnostic_members: values.diagnostics,
          expires_at: values.expires || null,
          enabled: values.enabled,
          expected_revision: key?.revision ?? 0,
        },
        operation,
      ),
  });
}

export function limitsEditor(c: ConsoleContextValue, path: string, current: any): void {
  const labels = ['本周期次数', '每分钟请求 RPM', '每分钟收费Token TPM', '在途请求上限', '费用预算（微美元）'];
  c.edit({
    title: '调整独立限额',
    fields: [
      ...['calls', 'rpm', 'tpm', 'concurrency', 'budget_micro_usd'].map((name, index) => ({
        name,
        label: labels[index],
        type: 'number',
        min: 0,
        value: current[name] ?? '',
        help: name === 'concurrency'
          ? '留空为不限；0 表示拒绝所有新请求；正整数为同时受理上限。调整只影响后续受理，不清零已用量。'
          : '留空无限；0为禁止；调整不会清零已用量。',
      })),
      { name: 'hard', label: '硬费用预算（需要供应商可信收费Token上界）', type: 'checkbox', value: current.hard },
    ],
    submit: values => {
      const body: Record<string, any> = {};
      for (const name of ['calls', 'rpm', 'tpm', 'concurrency', 'budget_micro_usd']) {
        body[name] = values[name] === '' ? null : Number(values[name]);
      }
      body.hard = values.hard;
      body.revision = current.revision;
      return c.api.request(path, 'PUT', body);
    },
  });
}

export async function requestDetail(c: ConsoleContextValue, id: string): Promise<void> {
  const value = await c.api.request(c.scoped(`workspace/requests/${encodeURIComponent(id)}`));
  const actions = [];
  const speech = value.usage_unit === 'characters';
  if (c.user.platform && (((value.legacy_pending ?? 0) > 0) || value.price_snapshots?.some((price: any) => price.price_id === 'legacy_unpriced'))) {
    actions.push({
      label: '核对历史价格与用量',
      onClick: () => {
        c.closeDetail();
        c.edit({
          title: '追加历史依据（不覆写受理快照）',
          fields: [
            { name: 'attempts', label: '全部dispatch尝试证据（JSON数组）', type: 'textarea', required: true, help: '每项含ordinal/upstream_id/historical_price_reference/input_tokens/output_tokens及四费率整数；依据不能用当前价代替历史价。' },
            { name: 'reason', label: '核对原因', required: true },
            { name: 'evidence', label: '可追溯证据引用', required: true },
          ],
          submit: (fields, operation) =>
            c.api.request(`workspace/requests/${id}/legacy-reconciliations`, 'POST', {
              expected_revision: value.revision ?? 0,
              attempts: JSON.parse(fields.attempts),
              reason: fields.reason,
              evidence: fields.evidence,
            }, operation),
        });
      },
    });
  }
  if (c.user.platform && speech) {
    // Any speech terminal outcome with unknown provider characters (success,
    // stopped or upstream_failed after the stream body was established) stays
    // pending; the platform records the authoritative count, which writes the
    // charge entry and releases the hold. Token reconciliation does not apply.
    if ((value.pending ?? 0) > 0 && (value.usage_characters === null || value.usage_characters === undefined)) {
      actions.push({
        label: '补录字符用量',
        onClick: () => {
          c.closeDetail();
          c.edit({
            title: '补录语音字符用量（不改写音频或请求）',
            fields: [
              { name: 'characters', label: '权威字符数', type: 'number', min: 0, required: true },
              { name: 'reason', label: '原因', required: true },
              { name: 'evidence', label: '可追溯证据引用', required: true },
            ],
            submit: (fields, operation) =>
              c.api.request(`speech/syntheses/${encodeURIComponent(id)}/reconciliation`, 'POST', {
                characters: Number(fields.characters),
                reason: fields.reason,
                evidence: fields.evidence,
                expected_revision: 0,
              }, operation),
          });
        },
      });
    }
  }
  if (c.user.platform && !speech) {
    actions.push({
      label: '核对尝试用量',
      onClick: () => {
        c.closeDetail();
        c.edit({
          title: '追加权威累计用量',
          fields: [
            { name: 'ordinal', label: '尝试序号', type: 'number', min: 1, max: 3, required: true },
            { name: 'input_tokens', label: '权威累计输入Tokens', type: 'number', min: 0, required: true },
            { name: 'output_tokens', label: '权威累计输出Tokens', type: 'number', min: 0, required: true },
            { name: 'revision', label: '受理核对版本', type: 'number', min: 1, value: value.revision ?? 1 },
            { name: 'reason', label: '原因', required: true },
            { name: 'evidence', label: '可追溯证据引用', required: true },
          ],
          submit: (fields, operation) =>
            c.api.request(`workspace/requests/${id}/reconciliations/${fields.ordinal}`, 'POST', {
              input_tokens: Number(fields.input_tokens),
              output_tokens: Number(fields.output_tokens),
              expected_revision: Number(fields.revision),
              reason: fields.reason,
              evidence: fields.evidence,
            }, operation),
        });
      },
    });
  }
  c.detail(`请求详情 · ${id}`, <RequestSummary value={value} onRecords={() => {
    // The delivered console narrowed the current list to this request while
    // keeping the scope the operator had already filtered on.
    c.setFilters({ ...c.filters, request_id: id });
    c.navigate('records');
  }} />, actions);
}

function RequestSummary({ value, onRecords }: { value: any; onRecords: () => void }) {
  const c = useConsole();
  const speech = value.usage_unit === 'characters';
  // The ledger row carries the capability-owned audio path (sync vs background).
  const audioPath = value.audio_path ?? `speech/syntheses/${encodeURIComponent(value.id)}/audio`;
  const [downloadName, setDownloadName] = useState('');
  const download = async () => {
    try {
      const blob = await c.api.download(c.scoped(`${audioPath}?download=1`));
      const address = URL.createObjectURL(blob);
      const anchor = document.createElement('a');
      anchor.href = address;
      anchor.download = `${value.voice_id || 'speech'}-${String(value.id).slice(0, 8)}.mp3`;
      anchor.click();
      window.setTimeout(() => URL.revokeObjectURL(address), 1000);
      setDownloadName(anchor.download);
    } catch (error) {
      c.notice(error instanceof Error ? error.message : String(error));
    }
  };
  return (
    <div>
      <LimitSummary report={value} />
      {speech ? (
        <div className="speech-detail">
          {value.audio_state === 'ready' ? (
            <>
              {/* 同源相对路径、会话 Cookie 鉴权；试听与下载读取同一 BLOB。 */}
              <audio controls preload="none" src={c.api.url(c.scoped(audioPath))} data-speech-detail-audio />
              <button type="button" onClick={() => void download()}>下载 MP3</button>
              {downloadName ? <small>{`已下载 ${downloadName}`}</small> : null}
            </>
          ) : (
            <div className="error">{value.audio_state === 'expired' ? '音频已过期，请重新生成；请求与费用记录保留。' : '本次请求没有音频。'}</div>
          )}
        </div>
      ) : null}
      <ActionButton label="在当前范围查看日志" onClick={onRecords} />
    </div>
  );
}

export function exportData(c: ConsoleContextValue, path: string): void {
  // ApiClient.downloadReport prefixes the management API base, exactly like
  // request(); passing '/admin/api/…' here would request /admin/api/admin/api/…
  // and every export would 404 after a long wait. X-Export-Rows lets an empty
  // result stay an explicit message instead of a header-only file download.
  c.api
    .downloadReport(c.scoped(path))
    .then(result => {
      if (result.kind === 'empty') {
        c.notice('当前筛选条件下无匹配记录，未导出数据');
        return;
      }
      const address = URL.createObjectURL(result.blob);
      const anchor = document.createElement('a');
      anchor.href = address;
      anchor.download = 'relay-export.csv';
      anchor.textContent = '下载CSV';
      anchor.click();
      window.setTimeout(() => URL.revokeObjectURL(address), 1000);
    })
    .catch(error => {
      if (isStale(error)) return;
      c.notice(error instanceof Error ? error.message : String(error));
    });
}

export { money, enumLabel };
