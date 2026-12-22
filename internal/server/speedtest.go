package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/charmbracelet/crush/internal/proto"
)

// handlePostWorkspaceModelSpeedTest
// 参数：HTTP 请求，body 为 proto.ModelSpeedTestRequest
// 核心流程：校验工作区与 provider/model → 以 SSE 立即下发响应头 → 把模型正文增量写成 delta 事件 →
//
//	结束写 done，运行期错误写 error；全程不落库
func (c *controllerV1) handlePostWorkspaceModelSpeedTest(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	req, ok := decodeJSON[proto.ModelSpeedTestRequest](c, w, r)
	if !ok {
		return
	}
	req.Provider = strings.TrimSpace(req.Provider)
	req.Model = strings.TrimSpace(req.Model)
	if req.Provider == "" || req.Model == "" {
		jsonError(w, http.StatusBadRequest, "provider and model are required")
		return
	}

	ws, err := c.backend.GetWorkspace(id)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	cfg := ws.Cfg.Config()
	if cfg == nil {
		jsonError(w, http.StatusInternalServerError, "workspace config is unavailable")
		return
	}
	if _, ok := cfg.Providers.Get(req.Provider); !ok {
		jsonError(w, http.StatusBadRequest, fmt.Sprintf("provider %q is not configured", req.Provider))
		return
	}
	if cfg.GetModel(req.Provider, req.Model) == nil {
		jsonError(w, http.StatusBadRequest, fmt.Sprintf("model %q is not available for provider %q", req.Model, req.Provider))
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher := http.NewResponseController(w)
	_ = flusher.Flush()

	// 动作：写出单条 SSE data 并立刻 flush → 结果：浏览器实时收到增量
	writeEvent := func(event proto.ModelSpeedTestEvent) error {
		data, err := json.Marshal(event)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return err
		}
		return flusher.Flush()
	}

	result, err := c.backend.ModelSpeedTest(r.Context(), id, req.Provider, req.Model, func(text string) error {
		return writeEvent(proto.ModelSpeedTestEvent{Type: "delta", Text: text})
	})
	if err != nil {
		// 客户端主动断开时上游返回 context.Canceled，不再往已关闭的连接写错误事件
		if r.Context().Err() != nil {
			return
		}
		_ = writeEvent(proto.ModelSpeedTestEvent{Type: "error", Message: err.Error()})
		return
	}
	_ = writeEvent(proto.ModelSpeedTestEvent{
		Type:         "done",
		OutputTokens: result.OutputTokens,
		FinishReason: result.FinishReason,
	})
}
