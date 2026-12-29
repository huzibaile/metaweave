package embedding

import (
	"net/http"
	"time"
)

// Ollama 的 /v1/embeddings 接口与 OpenAI 兼容：请求 {model,input:[...]}，
// 响应 data[{embedding,index}]。因此直接复用 OpenAI 兼容客户端，只额外注册
// "ollama" 这个提供方名称；BaseURL 需要包含 /v1（例如 http://127.0.0.1:11434/v1）。
func init() {
	Register("ollama", func(cfg Config) (Embedder, error) {
		timeout := cfg.Timeout
		if timeout <= 0 {
			timeout = 20 * time.Second
		}
		return NewClient(cfg.BaseURL, cfg.APIKey, cfg.Model, cfg.Dim, &http.Client{Timeout: timeout}), nil
	})
}
