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
});
