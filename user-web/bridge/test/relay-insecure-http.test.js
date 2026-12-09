import { afterEach, describe, expect, it, vi } from 'vitest';

// 背景：自建实例把 user-server 装在 NAS 上（http://192.168.x.x:8204），
// 旧边界只允许 http 环回，导致「消息采到了却发不出去」，日志是
// 「uplink flush 失败 / HTTP 中转失败或范围未确认」。
// 修复：默认仍拒绝私网明文 http；构建时 BRIDGE_ALLOW_INSECURE_HTTP=1 才放行 RFC1918。

async function loadRelay({ allowInsecure }) {
  vi.resetModules();
  if (allowInsecure) vi.stubGlobal('__BRIDGE_ALLOW_INSECURE_HTTP__', '1');
  else delete globalThis.__BRIDGE_ALLOW_INSECURE_HTTP__;
  return import('../src/background/http-relay.js');
}

afterEach(() => {
  delete globalThis.__BRIDGE_ALLOW_INSECURE_HTTP__;
  vi.unstubAllGlobals();
});

describe('转发边界：私网明文 http 放行开关', () => {
  it('私网判定只覆盖 RFC1918 / 链路本地 / IPv6 ULA', async () => {
    const { isPrivateHttpHost } = await loadRelay({ allowInsecure: false });
    for (const host of ['192.168.1.55', '10.0.0.7', '172.16.5.4', '172.31.255.254', '169.254.1.1', '127.0.0.1', '[fd00::1]', '[fe80::1]']) {
      expect(isPrivateHttpHost(host), host).toBe(true);
    }
    for (const host of ['8.8.8.8', '172.32.1.1', '172.15.1.1', 'example.com', '1.2.3.4']) {
      expect(isPrivateHttpHost(host), host).toBe(false);
    }
  });

  it('默认关闭：私网明文 http 仍被拒，环回照常放行', async () => {
    const { httpHostAllowed } = await loadRelay({ allowInsecure: false });
    expect(httpHostAllowed('localhost')).toBe(true);
    expect(httpHostAllowed('127.0.0.1')).toBe(true);
    expect(httpHostAllowed('[::1]')).toBe(true);
    expect(httpHostAllowed('192.168.1.55')).toBe(false);
    expect(httpHostAllowed('10.0.0.7')).toBe(false);
  });

  it('开关打开：放行私网，公网明文 http 依然拒绝', async () => {
    const { httpHostAllowed } = await loadRelay({ allowInsecure: true });
    expect(httpHostAllowed('192.168.1.55')).toBe(true);
    expect(httpHostAllowed('10.0.0.7')).toBe(true);
    expect(httpHostAllowed('localhost')).toBe(true);
    expect(httpHostAllowed('example.com')).toBe(false);
    expect(httpHostAllowed('203.0.113.9')).toBe(false);
  });
});
