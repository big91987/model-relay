import { describe, expect, it } from 'vitest';
import { characterCount, enumLabel, keyStatus, money } from '../src/shared/format';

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
});

describe('key status', () => {
  const now = Date.parse('2027-01-01T00:00:00Z');
  it('distinguishes grace and revocation', () => {
    expect(keyStatus({ enabled: true, revoked: false, generations: [] }, now)).toBe('已启用');
    expect(keyStatus({ enabled: true, revoked: false, generations: [{ retired: false, expires: '2027-01-01T01:00:00Z' }] }, now)).toBe('过渡中');
    expect(keyStatus({ enabled: true, revoked: true, generations: [] }, now)).toBe('已撤销');
    expect(keyStatus({ enabled: false, revoked: false, generations: [] }, now)).toBe('已停用');
    expect(keyStatus({ enabled: true, revoked: false, expires_at: '2026-01-01T00:00:00Z', generations: [] }, now)).toBe('已过期');
  });
});

describe('character count', () => {
  it('counts Unicode code points like the server rule', () => {
    expect(characterCount('你好世界！')).toBe(5);
    expect(characterCount('😀😀')).toBe(2);
  });
});
