import { describe, it, expect, beforeEach, vi } from 'vitest';

// 回归：全量同步报「遍历会话: 0」。
// 真机实测（抖音 www.douyin.com 新版私信面板）：
//   匹配到 13 项、可见仅 2 项；被丢弃的 11 项全是 id 属性齐全的真会话
//   （class=conversationConversationItemwrapper，attrs 带 data-e2e=conversation-item
//    与 data-hivebridge-peer-id）。
// 原因：面板用 fixed 定位，offsetParent 恒为 null，而枚举处用裸 offsetParent 过滤，
//       没有用同文件里专为该场景写的 isVisibleElement（getClientRects 优先）。
import { buildDouyinAdapter } from '../src/channels/douyin.js';

beforeEach(() => {
  document.body.innerHTML = '';
  vi.restoreAllMocks();
});

function seedPanel({ fixed = true } = {}) {
  const rows = [
    ['MS4wLjABAAAAPPUioi7TZWbhMc', '七仔仔', '16:05你好'],
    ['MS4wLjABAAAA4JBVOCFzmH2Bes', '同行', '11/284小时内在线'],
    ['MS4wLjABAAAAhtTwbb3DYLed-k', '中科蓝创设计服务号', '11/20智能客服接待'],
  ];
  document.body.innerHTML = `
    <div id="island_b69f5" style="${fixed ? 'position:fixed' : 'position:relative'}">
      ${rows.map(([id, name, tail]) => `
        <div class="conversationConversationItemwrapper"
             data-e2e="conversation-item"
             data-hivebridge-peer-id="${id}">
          <span class="item-header-name-eukBdz">${name}</span><span>${tail}</span>
        </div>`).join('')}
    </div>`;
  // 模拟真实浏览器：元素已布局（getClientRects 有值），但 offsetParent 为 null
  // （fixed 定位祖先 / 虚拟列表层）。jsdom 不做布局，所以两者都要打桩。
  for (const el of document.querySelectorAll('[data-e2e="conversation-item"]')) {
    Object.defineProperty(el, 'offsetParent', { get: () => null, configurable: true });
    el.getClientRects = () => [{ width: 300, height: 60, top: 0, left: 0, right: 300, bottom: 60 }];
  }
}

describe('抖音会话列表枚举：fixed 定位下不再误判不可见', () => {
  it('offsetParent=null 但 getClientRects 有值时，会话项必须计入（3 项全中）', () => {
    seedPanel({ fixed: true });
    const list = buildDouyinAdapter().getConversationList();
    expect(list.length).toBe(3);
    expect(list.map((c) => c.id)).toEqual([
      'MS4wLjABAAAAPPUioi7TZWbhMc',
      'MS4wLjABAAAA4JBVOCFzmH2Bes',
      'MS4wLjABAAAAhtTwbb3DYLed-k',
    ]);
    expect(list[0].name).toContain('七仔仔');
  });

  it('getClientRects 可用时优先于 offsetParent（两者结果一致）', () => {
    // jsdom 无布局：position:relative 下 offsetParent 同样为 null，所以两种定位都靠
    // getClientRects 命中——正好验证判定不再依赖 offsetParent。
    seedPanel({ fixed: true });
    const fixedList = buildDouyinAdapter().getConversationList();
    document.body.innerHTML = '';
    seedPanel({ fixed: false });
    const relList = buildDouyinAdapter().getConversationList();
    expect(fixedList.length).toBe(3);
    expect(relList.map((c) => c.id)).toEqual(fixedList.map((c) => c.id));
  });

  it('真实不可见（getClientRects 空且 offsetParent 为 null）仍被排除', () => {
    seedPanel();
    for (const el of document.querySelectorAll('[data-e2e="conversation-item"]')) {
      el.getClientRects = () => [];
    }
    expect(buildDouyinAdapter().getConversationList().length).toBe(0);
  });
});
