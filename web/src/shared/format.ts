// characterCount is the browser-side presentation mirror of the server's
// speech text rule: Unicode code points (Array.from splits surrogate pairs).
// It is not an authority: the server re-counts every submission and rejects an
// over-limit text. Keeping the count here means no page re-implements it.
export function characterCount(value: string): number {
  return Array.from(value).length;
}

// speechCountedCharacters mirrors the server's background-speech measure:
// after trimming, each Han code point counts 2 and every other code point
// counts 1. It is presentation only; the server re-counts and rejects an
// over-limit submission without truncating it.
const HAN = /\p{Script=Han}/u;
export function speechCountedCharacters(value: string): number {
  let count = 0;
  for (const character of Array.from(value.trim())) count += HAN.test(character) ? 2 : 1;
  return count;
}

export function list(value: any): any[] {
  if (Array.isArray(value)) return value;
  if (value && Array.isArray(value.items)) return value.items;
  if (value && Array.isArray(value.data)) return value.data;
  return [];
}

export function money(value: any): string {
  if (value === null || value === undefined) return '未知';
  const amount = BigInt(value);
  const negative = amount < BigInt(0);
  const absolute = negative ? -amount : amount;
  const whole = absolute / BigInt(1000000);
  const fraction = String(absolute % BigInt(1000000)).padStart(6, '0');
  return `${negative ? '-' : ''}${whole}.${fraction} USD`;
}

const labels: Record<string, Record<string, string>> = {
  routing_strategy: { weighted: '权重（默认）', low_latency: '低延迟优先' },
  strategy: { weighted: '权重（默认）', low_latency: '低延迟优先' },
  metric_name: {
    response_body_first_byte_ms: '响应体首字节（非首token）',
    first_output_delta_ms: '首个有效输出增量（非首token）',
  },
  sample_state: { unknown: '无本进程样本 / 未知', expired: '测量已过期（完成不续期）', insufficient: '有效样本不足3次', ready: '近期有效样本' },
  sample_acceptance: {
    accepted: '有效成功观测',
    not_success: '非成功，不采样',
    no_output_delta: '无有效输出增量',
    configuration_changed: '配置已变化，不采纳',
    out_of_order: '旧序列 / 旧测量，不采纳',
    invalidated_by_failure: '故障前在途观测已失效，不采纳',
    clock_invalid: '时钟异常，不采纳',
  },
  selection_reason: {
    explore: '有界探索（正常请求）',
    lowest_latency: '近期最低延迟',
    weighted_fallback: '未知回退权重',
    not_selected: '未选中',
  },
  role: { administrator: '租户管理员', developer: '开发者', finance: '财务观察者' },
  source_kind: { provider: '供应商API', self_hosted: '已有自托管', unspecified: '待确认' },
  usage_unit: { tokens: 'Token', characters: '字符' },
  // Operation labels mirror the durable machine values written by the ledger
  // projection. A request with no speech capability row is a Token request; an
  // unrecognised or absent value stays visibly unknown instead of guessing.
  operation_type: {
    token_request: 'Token 请求',
    speech_synthesis: '语音合成',
    speech_async_synthesis: '后台长文本配音',
    speech_clone_create: '声音复刻（创建音色）',
    speech_design_create: '音色设计（创建音色）',
  },
};

const calls: Record<string, string> = {
  started: '处理中',
  dispatching: '正在调用上游',
  success: '成功',
  rejected: '已拒绝',
  upstream_failed: '上游失败',
  upstream_rejected: '上游拒绝',
  stream_interrupted: '流式中断',
  timeout: '超时',
  canceled: '已取消',
  stopped: '已停止',
  process_interrupted: '进程中断',
  accepted: '后台合成中',
  submit_unknown: '提交结果未知',
  result_unavailable: '结果无法取回',
};
const checks: Record<string, string> = { checking: '核验中', success: '核验通过', failed: '核验失败', canceled: '已取消', unknown: '未知' };
const invitations: Record<string, string> = { pending: '待接受', accepted: '已接受', revoked: '已撤销', expired: '已过期' };

// enumLabel mirrors the existing Chinese vocabulary; unknown values keep the
// original token so operators can still diagnose them.
export function enumLabel(field: string, value: any, record: Record<string, any> = {}): string {
  if (value === null || value === undefined) {
    if (labels[field] || field === 'state') return '未知';
    return value as any;
  }
  const known = labels[field];
  if (known) return Object.prototype.hasOwnProperty.call(known, value) ? known[value] : `未知（${String(value)}）`;
  if (field === 'state') {
    const table = Object.prototype.hasOwnProperty.call(record, 'execution_revision')
      ? checks
      : Object.prototype.hasOwnProperty.call(record, 'account')
        ? invitations
        : calls;
    return Object.prototype.hasOwnProperty.call(table, value) ? table[value] : `未知（${String(value)}）`;
  }
  return value;
}

// keyAvailabilityText is presentation only: the server's `availability` field is
// the sole authority for whether a key may be used and why. A missing or
// unrecognised value stays visibly unknown instead of being shown as available.
const keyAvailability: Record<string, string> = {
  active: '已启用',
  rotation_grace: '过渡中',
  expired: '已过期',
  revoked: '已撤销',
  disabled: '已停用',
  no_live_generation: '无可用代际',
  tenant_paused: '租户已暂停',
  missing: '记录缺失',
  unknown: '归属未知',
};
export function keyAvailabilityText(key: any): string {
  const value = key?.availability;
  if (typeof value !== 'string' || value === '') return '未知';
  return Object.prototype.hasOwnProperty.call(keyAvailability, value) ? keyAvailability[value] : `未知（${value}）`;
}

// modelSourcesText is the single display rule for a model's candidate sources,
// shared by the overview and model pages. unspecified/absent kinds read as
// pending confirmation; an unknown kind stays diagnosable.
export function modelSourcesText(model: any): string {
  const items = Array.isArray(model?.summary?.sources) ? model.summary.sources : [];
  if (items.length === 0) return '无候选服务';
  return items.map((source: any) => `${source?.name ?? '未知'} · ${sourceKind(source?.source_kind)}`).join('；');
}

// modelLatencyText is the single display rule for the observed average of ended
// calls. No sample is an explicit "not measured", never zero or blank.
export function modelLatencyText(model: any): string {
  const value = model?.summary?.average_duration_ms ?? model?.average_duration_ms;
  if (value === null || value === undefined) return '未测（当前范围无已结束调用）';
  if (typeof value !== 'number' || !Number.isFinite(value)) return '未知';
  return `${value.toFixed(0)} ms（当前范围已结束调用均值）`;
}

export const TECHNICAL_FIELDS = ['url', 'alias', 'id', 'hint', 'account'];

export function sourceKind(value: any): string {
  return enumLabel('source_kind', value);
}
