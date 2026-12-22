package backend

import (
	"context"

	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/config"
)

// modelSpeedTester is implemented by the concrete agent coordinator. It stays
// separate from agent.Coordinator so test doubles do not need a new method.
type modelSpeedTester interface {
	SpeedTestModel(context.Context, config.SelectedModel, func(string) error) (agent.SpeedTestResult, error)
}

// ModelSpeedTest
// 参数：ctx 请求上下文；workspaceID 工作区；provider/model 要测速的渠道和模型；
//
//	onDelta 文本增量回调
//
// 核心流程：取工作区 coordinator，缺失时按交互式初始化 → 用同一套模型构建逻辑发起流式请求 →
//
//	透传增量，不写 session/message 表
func (b *Backend) ModelSpeedTest(ctx context.Context, workspaceID, provider, model string, onDelta func(string) error) (agent.SpeedTestResult, error) {
	var result agent.SpeedTestResult

	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return result, err
	}
	coord := ws.Coordinator()
	if coord == nil {
		if ws.App == nil {
			return result, ErrAgentNotInitialized
		}
		if err := b.InitAgent(ctx, workspaceID, true); err != nil {
			return result, err
		}
		coord = ws.Coordinator()
	}
	if coord == nil {
		return result, ErrAgentNotInitialized
	}

	tester, ok := coord.(modelSpeedTester)
	if !ok {
		return result, ErrAgentNotInitialized
	}
	return tester.SpeedTestModel(ctx, config.SelectedModel{Provider: provider, Model: model}, onDelta)
}
