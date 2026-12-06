import { describe, expect, it } from 'vitest';
import { characterCount, enumLabel, keyAvailabilityText, modelLatencyText, modelSourcesText, money } from '../src/shared/format';

describe('money', () => {
  it('uses integer micro USD with six decimals', () => {
    expect(money(1234567)).toBe('1.234567 USD');
    expect(money(-1500000)).toBe('-1.500000 USD');
  });
  it('never renders unknown as zero', () => {
    expect(money(null)).toBe('未知');
    expect(money(undefined)).toBe('未知');
  });
});

describe('enum labels', () => {
  it('maps known Chinese vocabulary and keeps unknown values', () => {
    expect(enumLabel('role', 'developer')).toBe('开发者');
    expect(enumLabel('state', 'success', {})).toBe('成功');
    expect(enumLabel('state', 'weird', {})).toBe('未知（weird）');
  });

  it('labels token and speech operation types without hiding unknown ones', () => {
    expect(enumLabel('operation_type', 'token_request')).toBe('Token 请求');
    expect(enumLabel('operation_type', 'speech_synthesis')).toBe('语音合成');
    expect(enumLabel('operation_type', 'speech_async_synthesis')).toBe('后台长文本配音');
    expect(enumLabel('operation_type', 'speech_clone_create')).toBe('声音复刻（创建音色）');
    expect(enumLabel('operation_type', 'speech_design_create')).toBe('音色设计（创建音色）');
    expect(enumLabel('operation_type', 'future_operation')).toBe('未知（future_operation）');
    // A characters row with no capability table keeps its type unknown instead
    // of being reported as a Token request.
    expect(enumLabel('operation_type', undefined)).toBe('未知');
    expect(enumLabel('usage_unit', 'tokens')).toBe('Token');
    expect(enumLabel('usage_unit', 'characters')).toBe('字符');
  });
});

describe('key availability', () => {
  it('renders the server reason for every lifecycle state', () => {
    expect(keyAvailabilityText({ availability: 'active' })).toBe('已启用');
    expect(keyAvailabilityText({ availability: 'rotation_grace' })).toBe('过渡中');
    expect(keyAvailabilityText({ availability: 'expired' })).toBe('已过期');
    expect(keyAvailabilityText({ availability: 'revoked' })).toBe('已撤销');
    expect(keyAvailabilityText({ availability: 'disabled' })).toBe('已停用');
    expect(keyAvailabilityText({ availability: 'no_live_generation' })).toBe('无可用代际');
    expect(keyAvailabilityText({ availability: 'tenant_paused' })).toBe('租户已暂停');
  });
  it('never infers availability in the browser', () => {
    // A legacy payload without the field must not be shown as usable.
    expect(keyAvailabilityText({ enabled: true, revoked: false, generations: [] })).toBe('未知');
    expect(keyAvailabilityText({ availability: 'future_state' })).toBe('未知（future_state）');
  });
});

describe('model source and latency display', () => {
  it('shares one source rule and keeps unknown kinds diagnosable', () => {
    expect(modelSourcesText({ summary: { sources: [{ name: 'alpha', source_kind: 'provider' }, { name: 'beta', source_kind: 'self_hosted' }] } })).toBe('alpha · 供应商API；beta · 已有自托管');
    expect(modelSourcesText({ summary: { sources: [{ name: 'gamma', source_kind: 'unspecified' }] } })).toBe('gamma · 待确认');
    expect(modelSourcesText({ summary: { sources: [{ name: 'delta', source_kind: 'future' }] } })).toBe('delta · 未知（future）');
    expect(modelSourcesText({ summary: { sources: [] } })).toBe('无候选服务');
    expect(modelSourcesText({})).toBe('无候选服务');
  });
  it('distinguishes no samples from measured values', () => {
    expect(modelLatencyText({ summary: { average_duration_ms: null } })).toBe('未测（当前范围无已结束调用）');
    expect(modelLatencyText({ summary: {} })).toBe('未测（当前范围无已结束调用）');
    expect(modelLatencyText({ summary: { average_duration_ms: 12.6 } })).toBe('13 ms（当前范围已结束调用均值）');
    expect(modelLatencyText({ summary: { average_duration_ms: '12' } })).toBe('未知');
  });
});

describe('character count', () => {
  it('counts Unicode code points like the server rule', () => {
    expect(characterCount('你好世界！')).toBe(5);
    expect(characterCount('😀😀')).toBe(2);
  });
});
