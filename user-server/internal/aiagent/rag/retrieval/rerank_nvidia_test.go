package ragretrieval

// NVIDIA NIM reranking 协议回归（protocol=nvidia）。
//
// 契约：
//   - 端点：{base}/v1/retrieval/nvidia/{model 去掉 nvidia/ 前缀}/reranking
//     （官方 invoke_url 已含 /reranking 时原样使用）
//   - 请求体：{model, query:{text}, passages:[{text}]}——不是 OpenAI 的
//     {query,documents}，也不是 TEI 的 {query,texts}
//   - 响应：{rankings:[{index,logit}]}；logit 可为负，由 normalizeRerankScores
//     做 sigmoid 归一后再套 rerankScoreFloor

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestResolveRerankEndpoint_Nvidia(t *testing.T) {
	cases := []struct {
		base, model, want string
	}{
		{"https://ai.api.nvidia.com", "nvidia/nemotron-3.5-rerank-8b",
			"https://ai.api.nvidia.com/v1/retrieval/nvidia/nemotron-3.5-rerank-8b/reranking"},
		// 裸模型名（无 vendor 前缀）也要能拼
		{"https://ai.api.nvidia.com", "nemotron-3.5-rerank-8b",
			"https://ai.api.nvidia.com/v1/retrieval/nvidia/nemotron-3.5-rerank-8b/reranking"},
		// 用户直接粘完整 invoke_url
		{"https://ai.api.nvidia.com/v1/retrieval/nvidia/nemotron-3.5-rerank-8b/reranking", "nvidia/nemotron-3.5-rerank-8b",
			"https://ai.api.nvidia.com/v1/retrieval/nvidia/nemotron-3.5-rerank-8b/reranking"},
		// 带 /retrieval/ 但缺 /reranking
		{"https://ai.api.nvidia.com/v1/retrieval/nvidia/nemotron-3.5-rerank-8b", "nvidia/nemotron-3.5-rerank-8b",
			"https://ai.api.nvidia.com/v1/retrieval/nvidia/nemotron-3.5-rerank-8b/reranking"},
	}
	for _, c := range cases {
		cfg := &RerankConfig{BaseURL: c.base, Model: c.model, Protocol: nvidiaProtocol}
		if got := resolveRerankEndpoint(cfg); got != c.want {
			t.Errorf("base=%s model=%s\n got=%s\nwant=%s", c.base, c.model, got, c.want)
		}
	}
}

func TestRerank_Nvidia_RequestAndResponseShape(t *testing.T) {
	var mu sync.Mutex
	var gotPath string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		gotPath, gotBody = r.URL.Path, body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		// 故意给负数 logit：验证下游 sigmoid 归一链路
		_, _ = w.Write([]byte(`{"rankings":[{"index":1,"logit":-1.32},{"index":0,"logit":-3.27}],"usage":{"prompt_tokens":10}}`))
	}))
	defer srv.Close()

	cfg := &RerankConfig{
		APIKey:     "sk-t" + "est",
		BaseURL:    srv.URL,
		Model:      "nvidia/nemotron-3.5-rerank-8b",
		Enabled:    true,
		Timeout:    5,
		MaxRetries: 1,
		Protocol:   nvidiaProtocol,
	}
	results, err := NewLocalRerankerWithConfig(cfg).Rerank(context.Background(), "向量检索", []RerankDoc{
		{ID: "d0", Content: "文档零"},
		{ID: "d1", Content: "文档一"},
	})
	if err != nil {
		t.Fatalf("rerank: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()

	if want := "/v1/retrieval/nvidia/nemotron-3.5-rerank-8b/reranking"; gotPath != want {
		t.Errorf("path=%s want=%s", gotPath, want)
	}
	// 请求体形状：query 是对象、passages 是对象数组，model 同时出现在体里
	q, ok := gotBody["query"].(map[string]any)
	if !ok || q["text"] != "向量检索" {
		t.Errorf("query 形状不对: %#v", gotBody["query"])
	}
	ps, ok := gotBody["passages"].([]any)
	if !ok || len(ps) != 2 {
		t.Fatalf("passages 形状不对: %#v", gotBody["passages"])
	}
	if p0, _ := ps[0].(map[string]any); p0["text"] != "文档零" {
		t.Errorf("passages[0].text=%v", p0["text"])
	}
	if _, exists := gotBody["documents"]; exists {
		t.Error("NVIDIA 协议不应发送 documents 字段")
	}
	if gotBody["model"] != "nvidia/nemotron-3.5-rerank-8b" {
		t.Errorf("model=%v", gotBody["model"])
	}

	// 真实量纲：相关 -1.32 / 不相关 -3.27（均 < floor 0.3）。nvidia 协议不做概率过滤，两条都应保留且按 logit 降序
	if len(results) != 2 {
		t.Fatalf("结果数=%d want=2", len(results))
	}
	if results[0].ID != "d1" {
		t.Errorf("排序错：首位应为 d1，实际 %s", results[0].ID)
	}
	if results[0].Score <= results[1].Score {
		t.Errorf("分数未归一或未排序：%v <= %v", results[0].Score, results[1].Score)
	}
	if results[0].Score > 1 || results[0].Score < 0 {
		t.Errorf("分数未落入 0~1：%v", results[0].Score)
	}
	if !strings.HasPrefix(results[0].ID, "d") {
		t.Errorf("ID 丢失：%s", results[0].ID)
	}
}
