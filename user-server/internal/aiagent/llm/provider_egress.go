// provider_egress.go LLM provider 出站基址防线（F-S090-02 / F-S069-04）。
//
// 威胁面：provider 的 base_url 由管理接口（租户 admin 亦可）写入，随后服务端
// 以该地址发起 POST /chat/completions 并把响应内容/错误文本回给调用方——这是一条
// 认证后的 SSRF：可探测内网、读云元数据、把租户 Key 送去任意主机。
//
// 两层校验（与 pkg/urlguard 的文件头同口径，缺一不可）：
//   - 配置期 ValidateProviderBaseURL：创建/更新/测试前把坏地址挡在落库前
//     （仅 http/https、禁 userinfo、禁环回/RFC1918/链路本地/元数据/CGNAT）。
//   - 拨号期 guardedLLMHTTPClient：urlguard.GuardedTransport 在 DialContext.Control
//     回调里复校，DNS rebinding/重定向之后依然生效；不跟随重定向、不读环境代理、
//     响应体封顶。
//
// 平台自有 provider（config.yaml 的本地推理 / 平台运营方配置的内网网关）需要访问
// 私网，由 ProviderConfig.AllowPrivateBaseURL 显式放行；租户经接口创建的 provider
// 永远拿不到这个放行位。
package llm

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"hivemtk-user/internal/pkg/urlguard"
)

// ErrProviderBaseURLBlocked provider base_url 未通过出站策略。
var ErrProviderBaseURLBlocked = errProviderBaseURLBlocked{}

type errProviderBaseURLBlocked struct{}

func (errProviderBaseURLBlocked) Error() string {
	return "provider base_url 未通过出站安全校验"
}

// maxLLMResponseBytes LLM 响应体上限（32MB，与 connector/platform 客户端同口径）。
// 上游（尤其被 SSRF 打到的内网服务）可能返回无界响应，io.ReadAll 无上限等于把
// 进程内存交给对端。超限直接报错，不静默截断。
const maxLLMResponseBytes int64 = 32 << 20

// allowInsecureBaseURL 是否放开「明文 http + 私网/环回基址」限制。
//
// 默认关闭（fail-closed）：租户可写的 provider 基址只允许 https 公网目标，
// 避免 API Key 明文出网、避免认证后 SSRF 打内网管理面。
// 部署方显式设 LLM_ALLOW_INSECURE_BASE_URL=1 时放开——典型场景：模型网关
// （one-api / vLLM / 内网推理服务）与 user-server 同处可信内网且只能走 http。
// 开启后仍保留的防线：拒绝 userinfo、fragment、反斜杠、云元数据主机名。
func allowInsecureBaseURL() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("LLM_ALLOW_INSECURE_BASE_URL"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// ValidateProviderBaseURL 配置期 provider 基址校验（租户/管理写口）。
//
// 策略：
//   - 只允许 https。明文 http 会把租户 API Key 暴露给链路上的任何中间人；
//     平台自有的内网/本地推理 provider 走 config.yaml 装配，不经本函数。
//     LLM_ALLOW_INSECURE_BASE_URL=1 时放开 http（见 allowInsecureBaseURL）。
//   - 拒绝 URL 内嵌 userinfo（`https://key@host` 会把凭据写进日志/错误文本）。
//   - 主机为 IP 字面量或可解析域名时，逐 IP 拒绝环回/私网/链路本地/未指定/
//     CGNAT/云元数据（urlguard.CheckIP 是唯一事实源）。该步同样受上述开关控制。
//   - 域名解析失败时不硬拒（离线单测/构建机无 DNS），拨号期 GuardedTransport
//     仍会复校——这是「配置期 + 运行期」两层里的第二层。
func ValidateProviderBaseURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("%w: 解析失败: %v", ErrProviderBaseURLBlocked, err)
	}
	allowInsecure := allowInsecureBaseURL()
	switch u.Scheme {
	case "https":
	case "http":
		if !allowInsecure {
			return fmt.Errorf("%w: 仅允许 https，实际 %q（明文 http 会暴露 API Key；如需内网明文网关请设 LLM_ALLOW_INSECURE_BASE_URL=1）", ErrProviderBaseURLBlocked, u.Scheme)
		}
	case "":
		return fmt.Errorf("%w: 缺少 scheme（需要 https://）", ErrProviderBaseURLBlocked)
	default:
		return fmt.Errorf("%w: 仅允许 https，实际 %q", ErrProviderBaseURLBlocked, u.Scheme)
	}
	if u.User != nil {
		return fmt.Errorf("%w: base_url 不得内嵌凭据（userinfo）", ErrProviderBaseURLBlocked)
	}
	// fragment 不参与请求，但常被用来伪装 URL（`host#@127.0.0.1`）；反斜杠在
	// net/url 与下游解析器之间语义不一致，是经典 SSRF 绕过段（F-S069-02）。
	if u.Fragment != "" || strings.Contains(raw, "#") || strings.Contains(raw, "\\") {
		return fmt.Errorf("%w: base_url 不得包含 fragment 或反斜杠", ErrProviderBaseURLBlocked)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("%w: 缺少主机名", ErrProviderBaseURLBlocked)
	}
	if ip := net.ParseIP(host); ip != nil {
		if err := urlguard.CheckIP(ip); err != nil && !allowInsecure {
			return fmt.Errorf("%w: %v", ErrProviderBaseURLBlocked, err)
		}
		return nil
	}
	switch strings.ToLower(strings.TrimSuffix(host, ".")) {
	case "metadata.google.internal", "metadata":
		// 云元数据端点永远不是合法模型网关，开关也不放行。
		return fmt.Errorf("%w: 拒绝内部/元数据主机名 %q", ErrProviderBaseURLBlocked, host)
	case "localhost", "localhost.localdomain":
		if !allowInsecure {
			return fmt.Errorf("%w: 拒绝内部/元数据主机名 %q", ErrProviderBaseURLBlocked, host)
		}
	}
	ips, lookupErr := net.LookupIP(host)
	if lookupErr != nil || len(ips) == 0 {
		// 解析不了不在这里判死：拨号期复校仍然生效。
		return nil
	}
	for _, ip := range ips {
		if err := urlguard.CheckIP(ip); err != nil && !allowInsecure {
			return fmt.Errorf("%w: %s → %v", ErrProviderBaseURLBlocked, host, err)
		}
	}
	return nil
}

// ValidateProviderAPIType 配置期协议校验（F-S069-04）。
//
// 现状：请求体/响应解析是 OpenAI 兼容格式，azure 仅差鉴权头（已由
// callProvider 补 `api-key`）；anthropic Messages API 的 body/response 都没有
// 适配，配成 anthropic 只会 400。与其让它在调用期以厂商报错的形式出现，
// 不如在配置期明确拒绝。
func ValidateProviderAPIType(apiType string) error {
	switch strings.ToLower(strings.TrimSpace(apiType)) {
	case "", "openai", "azure":
		return nil
	case "anthropic":
		return fmt.Errorf("api_type=anthropic 的 Messages 协议适配尚未实现，请改用 OpenAI 兼容端点（api_type=openai）")
	default:
		return fmt.Errorf("不支持的 api_type %q（仅 openai/azure）", apiType)
	}
}

// guardedLLMHTTPClient 直连 provider 的出站客户端。
//
//   - Transport 走 urlguard.GuardedTransport：拨号期逐 IP 复校，DNS rebinding 无效；
//     刻意不设 Proxy，避免环境代理把目标换掉。
//     LLM_ALLOW_INSECURE_BASE_URL=1 时改用无拨号期复校的 Transport——开关声明
//     「模型网关在内网」，内网地址正是合法目标（否则配置期放行、调用期仍被拒）。
//   - 不跟随重定向：3xx 原样返回（目标不在校验范围内，且 Authorization 会被带过去）。
//   - Timeout 由调用方按 provider/route 控制，这里只兜底连接级超时。
func guardedLLMHTTPClient() *http.Client {
	var tr *http.Transport
	if allowInsecureBaseURL() {
		tr = &http.Transport{}
	} else {
		tr = urlguard.GuardedTransport()
	}
	tr.MaxIdleConnsPerHost = 8
	tr.IdleConnTimeout = 90 * time.Second
	return &http.Client{
		Transport: tr,
		Timeout:   DefaultLLMHTTPTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// readBoundedLLMBody 读响应体并封顶；超限返回错误而不是截断后的半截 JSON。
func readBoundedLLMBody(r io.Reader) ([]byte, error) {
	return readBoundedBody(r, maxLLMResponseBytes)
}

// readBoundedBody 通用响应体封顶读取（embedding/rerank 复用，限额由调用方给）。
func readBoundedBody(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("上游响应体超 %dMB 上限，已停止读取", limit>>20)
	}
	return b, nil
}

// truncateLLMBody 错误文本里的响应体截断（避免把内网页面/元数据文档原样回给调用方）。
func truncateLLMBody(b []byte) string {
	return truncateBody(b, 500)
}

// truncateBody 错误文本截断的通用实现（embedding/rerank 复用）。
func truncateBody(b []byte, limit int) string {
	if limit < 0 {
		limit = 0
	}
	if len(b) <= limit {
		return string(b)
	}
	return string(b[:limit]) + "...(truncated)"
}
