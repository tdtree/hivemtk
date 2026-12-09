import { describe, expect, it } from 'vitest';
import { accountFallbackFromCode } from '../src/content/common.js';

// 背景：抖音 /chat 在指纹浏览器里读不到 window.SSR_RENDER_DATA，getAccountId() 返回空时
// 调用方会退化成 'default'，而下行轮询在 accountId==='default' 时拒发 →
// 「私信进得来、AI 回复出不去」。兜底标识由识别码派生：同码恒同值、异码不同值、空码为空。
describe('账号标识兜底（识别码派生）', () => {
  it('同一识别码恒得同一标识', () => {
    const a = accountFallbackFromCode('cid_djaIq1gqxqUx_Qf2PH8zep0X');
    const b = accountFallbackFromCode('  cid_djaIq1gqxqUx_Qf2PH8zep0X  ');
    expect(a).toBe(b);
    expect(a).toMatch(/^cid-[0-9a-f]{8}$/);
  });

  it('不同识别码得到不同标识，且都不是 default', () => {
    const douyin = accountFallbackFromCode('cid_djaIq1gqxqUx_Qf2PH8zep0X');
    const xhs = accountFallbackFromCode('cid_9vx0Gb2QisnTzDy8o_o7r0F5');
    expect(douyin).not.toBe(xhs);
    expect(douyin).not.toBe('default');
    expect(xhs).not.toBe('default');
  });

  it('识别码为空时返回空串，调用方保持旧行为（回退 default 并 fail-closed）', () => {
    expect(accountFallbackFromCode('')).toBe('');
    expect(accountFallbackFromCode('   ')).toBe('');
    expect(accountFallbackFromCode(undefined)).toBe('');
  });
});
