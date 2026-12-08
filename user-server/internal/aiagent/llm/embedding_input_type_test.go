package llm

// 非对称 embedding 模型的 input_type 分流回归（NVIDIA nemotron-* 等）。
//
// 契约：
//   - 批量 Embed（建库/索引侧）发送配置里的 InputType（通常 passage）；
//   - EmbedOne（检索侧）自动改发 query，调用方无需区分；
//   - InputType 留空则完全不发送该字段——对称模型（bge-m3 等）与既有端点
//     的行为必须逐字节不变，否则老部署会在上游收到未知参数。

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestEmbeddingService_InputTypeRouting(t *testing.T) {
	var mu sync.Mutex
	var got []map[string]any

	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		got = append(got, body)
		mu.Unlock()

		// 按 input 条数回同样数量的 1024 维向量
		n := 1
		if arr, ok := body["input"].([]any); ok && len(arr) > 0 {
			n = len(arr)
		}
		data := make([]map[string]any, n)
		for i := 0; i < n; i++ {
			vec := make([]float64, 1024)
			vec[0] = 0.01
			data[i] = map[string]any{"object": "embedding", "index": i, "embedding": vec}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
	}))
	defer mock.Close()

	svc := NewEmbeddingService()
	base := EmbeddingConfig{
		BaseURL:           mock.URL,
		Model:             "nvidia/nemotron-3.5-embed-1b",
		Dimension:         1024,
		RequestDimensions: 1024,
		APIType:           "openai",
		RequestTimeout:    5,
		MaxRetries:        1,
	}

	// 1) 非对称模式：建库 → passage
	asym := base
	asym.InputType = embeddingInputTypePassage
	if _, err := svc.Embed(context.Background(), &asym, []string{"文档一", "文档二"}); err != nil {
		t.Fatalf("Embed 失败: %v", err)
	}

	// 2) 非对称模式：检索 → query（调用方不需要自己改）
	if _, err := svc.EmbedOne(context.Background(), &asym, "查询词"); err != nil {
		t.Fatalf("EmbedOne 失败: %v", err)
	}

	// 3) 对称模式：不发送 input_type
	sym := base
	if _, err := svc.Embed(context.Background(), &sym, []string{"文档"}); err != nil {
		t.Fatalf("Embed(对称) 失败: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(got) != 3 {
		t.Fatalf("期望 3 次请求，实际 %d", len(got))
	}
	if v, _ := got[0]["input_type"].(string); v != embeddingInputTypePassage {
		t.Errorf("建库侧应发 passage，实际 %q", v)
	}
	if v, _ := got[1]["input_type"].(string); v != embeddingInputTypeQuery {
		t.Errorf("检索侧应发 query，实际 %q", v)
	}
	if _, exists := got[2]["input_type"]; exists {
		t.Errorf("对称模型不应发送 input_type，实际 %v", got[2]["input_type"])
	}
	// dimensions 在非对称模式下同样必须带上（NVIDIA 默认 4096，需显式 1024）
	if v, _ := got[0]["dimensions"].(float64); int(v) != 1024 {
		t.Errorf("建库侧应带 dimensions=1024，实际 %v", got[0]["dimensions"])
	}
}
