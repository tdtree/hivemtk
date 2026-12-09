# 自建实例接入抖音/小红书私信（HiveBridge）

> 适用：单机自建部署（`docker-compose` 三容器）。
> 本文所有结论均在 DX4600 实例上实测过，命令可直接复现。
> 文中不含任何密钥；识别码请从自己实例读取。

## 0. 为什么开源版看不到抖音/小红书

`user-server/internal/pkg/edition/edition.go` 把国内渠道做成版本分级：

```go
FeatureDomesticChannels = "channels.domestic"
featureEntitlements = map[string]map[string]bool{
	TypeOpensource: {FeatureDomesticChannels: false},
	TypeCustom:     {FeatureDomesticChannels: true},
}
```

`domesticChannelCodes` 覆盖 17 个渠道码（douyin / xiaohongshu / kuaishou / xianyu /
wecom / weixin / personal_wx / qq / feishu / dingtalk / jd / bilibili / weibo / pdd /
taobao / douyin_shop / kuaishou_shop）。`opensource` 下 `service/channel.go` 与
`repository/channel.go` 逐处过滤，所以 `/api/channels` 只剩国外渠道。

**这是上游的授权分级，不是 bug。** 自建实例按实际授权自行决定：

```bash
# /volume1/docker/hivemtk/.env
EDITION=custom
```

改完 `docker compose up -d mtk-app`（改 env 会自动重建容器）。

实测结果：解锁前 `/api/channels` 无 douyin；解锁后 27 条渠道，含
`douyin / xiaohongshu / kuaishou / jd / bilibili / weibo / pdd / taobao / douyin_shop / kuaishou_shop` 等。

## 1. 系统里没有「扫码登录」是设计如此

HiveBridge 不走「应用内扫码拿 token」路线，而是**复用你浏览器里已在官网登录的会话**：

```
你在 douyin.com / xiaohongshu.com 官网扫码登录
        ↓（浏览器已有 cookie）
扩展的 content script 注入页面，读私信 DOM
        ↓  POST /api/channelbus/gateway
user-server 统一收件箱 → AI 智能体
        ↓  GET /api/channelbus/outbox（SSE 或轮询）
扩展回写网页输入框并模拟发送 → ACK 回执
```

所以**登录动作发生在平台官网**，二维码由抖音/小红书官网自己出。系统这边只需要
一枚渠道识别码来认领「这条上报属于哪个租户的哪个账号」。

## 2. 建账号拿识别码（桥接鉴权的唯一凭据）

界面：`/channels/accounts` 新建「抖音」或「小红书」账号 →
`/channels/identify-codes` 查看明文码。

API 等价操作：

```bash
# 1) 取渠道 id
curl -s -H "Authorization: Bearer $T" "$BASE/api/channels" \
  | jq '.data.list[] | select(.code=="douyin") | .id'

# 2) 建账号（identify_code 由服务端生成）
curl -s -X POST "$BASE/api/channel-accounts" \
  -H "Authorization: Bearer $T" -H "Content-Type: application/json" \
  -d '{"channel_id":<douyin_id>,"name":"抖音-账号A"}'
# → data.identify_code: "cid_xxxxxxxx..."
```

识别码形如 `cid_` + 32 位。**重置后旧码立即失效**（在途窗口除外），
所有已装扩展都要同步改，否则上报 401。

## 3. 桥接协议自检（不装扩展也能验）

协议在 `/api/channelbus/*`（**不是** `/api/bridge/*`，那组只有 `/bridge/accounts`、
`/bridge/send`、`/bridge/extension/package`）。鉴权头是 `X-Channel-Identify-Code`。

```bash
C=cid_你的识别码

# 能力探针（扩展启动时调）
curl -s -H "X-Channel-Identify-Code: $C" "$BASE/api/channelbus/capabilities"
# → 200 {"poll_interval_ms":1500,"follow_user_channels":[...],"patrol_unread_first_channels":[...]}

# 上行（客户私信入站）
curl -s -X POST -H "X-Channel-Identify-Code: $C" -H "Content-Type: application/json" \
  -d '{"schema_version":"hivemtk.channel.v1","action":"report","channel":"douyin",
       "messages":[{"event_id":"e1","conversation_id":"c1","sender_id":"peer",
                    "sender_type":"customer","msg_type":"text","content":"你好"}]}' \
  "$BASE/api/channelbus/gateway"
# → {"status":"ok","acks":[{"event_id":"e1","status":"accepted"}]}
# 落库：message_hub(platform=douyin, direction=inbound, status=received)

# 在线心跳（账号必须在线，下行才发得出去）
curl -s -X POST -H "X-Channel-Identify-Code: $C" -H "Content-Type: application/json" \
  -d '{"schema_version":"hivemtk.channel.v1","action":"heartbeat","channel":"douyin","account_id":"1"}' \
  "$BASE/api/channelbus/gateway"
# → {"online":true}

# 下行拉取（delivery_protocol 必填，缺了返回 426）
curl -s -H "X-Channel-Identify-Code: $C" \
  "$BASE/api/channelbus/outbox?channel=douyin&account_id=1&delivery_protocol=4"
```

ACK 必须**原样回传** outbox 给的 `tenant_id / platform / account_id / msg_id /
conversation_id / claimed_at / push_attempts`：

```json
{"v":4,"items":[{"tenant_id":1,"platform":"douyin","account_id":"1",
  "msg_id":"mh:xxxx","conversation_id":"c1",
  "claimed_at":"2026-12-09T15:04:30.625694+08:00","push_attempts":1,"status":"delivered"}]}
```

> 手工 curl 验证时容易踩 `stale_claim`：claim 有租约，隔几分钟再 ACK 就会过期。
> 真实扩展是秒级回执，不会触发。

## 4. 装扩展

扩展源码在仓库 `user-web/bridge/`（Manifest V3 + esbuild，纯 JavaScript）。
仓库自带的 `/api/bridge/extension/package` 下载页在**未接入平台的自建实例上返回 404**
（「平台尚未上架桥接扩展包」），所以自建要走本地构建：

```bash
cd user-web/bridge
npm install
npm run build          # 产物目录 dist/
npm test               # 已知基线：75 failed / 1545 passed（本机 Windows 环境既有失败，与本改动无关）
```

### 扩展 ID 已固定（团队只需配一次白名单）

`manifest.json` 顶层加了 `key`（RSA-2048 公钥）。Chrome 有 `key` 时按公钥派生 ID，
**不再看安装路径**，所以所有人加载同一份包得到同一个 ID：

```
chrome-extension://pkdegmheeofdglhondciiaeoblkaaghd
```

- 没有 `key` 时，unpacked 扩展的 ID 由**绝对路径** SHA256 派生，换机器/换目录就换 ID，
  每个同事都得各自上报一次
- 私钥存在仓库外 `C:/code/hivemtk-bridge-signing-key.pem`，仅在需要签 `.crx` 时才用
- 该 ID 不进平台视野：`manifest.json` 无 `web_accessible_resources`、源码零 `chrome.runtime.getURL`，
  页面无法读取扩展身份；抖音等平台只看到真实浏览器的请求特征

Chrome：`chrome://extensions` → 开发者模式 → 「加载已解压的扩展程序」→ 选 `dist/`（或解压后的 zip）。

popup 三个字段：

| 字段 | 填什么 | 本实例取值 |
|---|---|---|
| 服务端地址 | user-server 的 http 地址 | `http://192.168.1.55:8204`（ZeroTier: `http://192.168.192.129:8204`） |
| 通道识别码 | `/channels/identify-codes` 的明文码 | 每个渠道账号一枚，形如 `cid_xxx` |
| 租户短码 | 仅 SaaS 多租户需要；单机留空 | 留空（`TENANT_MODE=off`） |

点「测试连接」应返回 200（读 capabilities）。**识别码留空则所有请求 401。**

### ⚠️ 第二个必踩的坑：扩展拒绝私网明文 http

`src/background/http-relay.js` 的转发边界原本只允许 `http://localhost|127.0.0.1|[::1]`，
自建实例填 `http://192.168.1.55:8204` 会被判「配置边界不合法」，而这条异常在调用侧被
兜底成一句 `HTTP 中转失败或范围未确认`——**症状是「消息采到了却发不出去」**：

```
[bridge:uplink] uplink flush 失败，2 条保留待重传 HTTP 中转失败或范围未确认
[bridge:content] 桥接统计 {channel: 'douyin', active: true, inbound: 8, ...}
```

修复是默认关闭的构建开关（开源默认行为零变化）：

```bash
BRIDGE_ALLOW_INSECURE_HTTP=1 npm run build
```

打开后放行 RFC1918 / 169.254 / IPv6 ULA 与链路本地，**公网明文 http 仍拒绝**。
判定函数与开关语义由 `test/relay-insecure-http.test.js` 钉死（3 组 19 断言）。

```bash
# 两个开关一起构建自建包
BRIDGE_ONLINE_SERVER=http://192.168.1.55:8204 BRIDGE_ALLOW_INSECURE_HTTP=1 npm run build
```

> 注意：`dist` 是 minify 产物，中文字符串会被转成 `\uXXXX`。用 grep 查中文会误判为
> 「没编进去」，要验证请用 `node -e` 读 UTF-8 后 `includes`，或直接搜正则字面量。

### ⚠️ 必踩的坑：扩展来源被 CORS 拦

`internal/router/router.go` 对 `chrome-extension://` 来源是 **fail-closed**：
未登记就只回预检头、**不回 `Access-Control-Allow-Origin`**，浏览器直接拦掉所有请求，
服务端日志留 `[CORS] 拒绝未列入 CORS_ALLOWED_EXTENSIONS 的扩展来源: chrome-extension://xxx`。

```bash
CORS_ALLOWED_EXTENSIONS=chrome-extension://pkdegmheeofdglhondciiaeoblkaaghd   # 逗号分隔可配多个
```

改完 `docker compose up -d mtk-app`。**这一步不做，扩展装上也完全用不了。**
实测：该 ID 预检 204 + `Access-Control-Allow-Origin` 回显；其它扩展 ID 无 ACAO（仍拒绝）。

### 扫码登录发生在平台官网

扩展不提供应用内扫码。登录抖音/小红书是在官网完成的：

- 抖音：`https://www.douyin.com/chat`（登录后进入私信页，content script 在 `/chat` 路径上匹配）
- 小红书：`https://www.xiaohongshu.com/chat`

登录后停留在私信页，扩展会实时上报新消息；会话切换/刷新时回填历史（不触发 AI，防回环）。

### AI 自动回复还需绑定智能体

账号只进收件箱、不自动回，是因为 `channel_accounts.auto_reply_agent_id` 为空。
要自动回需在渠道账号上绑定「自动回复智能体」，并按需开启私信自动回复
（`private_reply_enabled` + `private_reply_message_threshold`，见
`internal/service/account_message_gate.go`）。

## 5. 排障对照表

| 现象 | 原因 | 处理 |
|---|---|---|
| `/api/channels` 没有抖音/小红书 | `EDITION` 仍是 opensource | `.env` 设 `EDITION=custom` 后重建容器 |
| `/api/channelbus/*` 返回 503「桥接通道未配置账号识别码」 | 一个渠道账号都没有 | 按第 2 步建账号 |
| 401「缺少 X-Channel-Identify-Code」 | 扩展没填码 / 码被重置过 | popup 重新填 / 在识别码页重置后同步 |
| 426「delivery_protocol=4 required」 | 下行缺协议版本参数 | 扩展侧补 `delivery_protocol=4`（当前版本已带） |
| ACK 返回 `stale_claim` | claim 租约过期 | 正常现象，确认扩展是秒级回执即可 |
| 扩展请求全被拦、日志有 `[CORS] 拒绝未列入` | 第 4 步白名单没配 | 配 `CORS_ALLOWED_EXTENSIONS` |
| `/api/bridge/extension/package` 404 | 自建实例未接入平台 | 本地构建扩展，不用下载页 |

## 6. 关于 OpenMediaCrawl（Tommyapi/OpenMediaCrawl）

定位不同，别混淆：它是**公开内容采集**（关键词搜索、作品详情、博主主页、评论、
媒体下载、断点续爬），纯 Node + 平台签名（x-s / a_bogus，源自 catbus），
不依赖浏览器；自带的 `auth login` 才是扫码登录小红书并存 cookie。

它**不是**私信通道。要用它补「私信」需要先确认其 API 层是否有 DM 端点（待评估）。
可行性评估结论见 `C:/code/omc-review.md`（本地，未入库）。
