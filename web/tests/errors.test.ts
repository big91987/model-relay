import { describe, expect, it } from 'vitest';
import { errorMessage } from '../src/shared/errors';

describe('error dictionary', () => {
  it('maps known codes to Simplified Chinese', () => {
    expect(errorMessage('unauthorized')).toBe('未登录或会话已失效');
    expect(errorMessage('tenant_calls_exceeded')).toBe('本周期调用次数已用尽');
  });
  it('keeps unknown codes for diagnostics', () => {
    expect(errorMessage('controlled_unknown')).toBe('未知错误（controlled_unknown）');
    expect(errorMessage('')).toBe('未知');
  });
  it('distinguishes the tenant and current-key pending scopes in Chinese', () => {
    expect(errorMessage('tenant_unbounded_usage_pending')).toContain('租户共享预算');
    expect(errorMessage('tenant_unbounded_usage_pending')).toContain('核对');
    expect(errorMessage('key_unbounded_usage_pending')).toContain('当前 Key');
    expect(errorMessage('key_unbounded_usage_pending')).toContain('核对');
    expect(errorMessage('tenant_historical_usage_pending')).toContain('租户共享预算');
    expect(errorMessage('tenant_historical_usage_pending')).toContain('核对');
    expect(errorMessage('key_historical_usage_pending')).toContain('当前 Key');
    expect(errorMessage('key_historical_usage_pending')).toContain('核对');
  });
  it('keeps the legacy pending codes readable', () => {
    expect(errorMessage('historical_usage_pending')).toBe('历史用量待确认');
    expect(errorMessage('unbounded_usage_pending')).toBe('用量上界待确认');
  });
});
