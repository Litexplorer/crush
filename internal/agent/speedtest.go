package agent

import (
	"context"
	"fmt"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/config"
)

// speedTestPrompt is the fixed prompt shared by every speed test so results
// across providers and models are comparable. Keep it stable and update
// speedTestPromptVersion when changing the wording.
const speedTestPrompt = `请用简体中文写一篇约 3000 字的说明文，主题是「城市清晨的声音」。
要求：
1. 连续自然段写作；
2. 不使用标题、列表、表格、代码块或 Markdown 标记；
3. 内容具体，避免重复和提前总结；
4. 尽量写满 3000 字。`

const (
	speedTestPromptVersion = "v1"
	speedTestMaxTokens     = int64(8192)
)

// SpeedTestResult carries the metadata returned by a single speed test run.
// OutputTokens stays zero when the provider does not report usage.
type SpeedTestResult struct {
	OutputTokens int64
	FinishReason string
}

// SpeedTestModel
// 参数：ctx 请求上下文；sel 要测速的 provider/model 选择；onDelta 文本增量回调
// 核心流程：复用正常聊天的 provider 构建和凭证刷新 → 固定 prompt 直接流式调用模型 →
//
//	忽略 reasoning 增量与工具，只把正文增量交给回调 → 收集结束原因与 usage
func (c *coordinator) SpeedTestModel(ctx context.Context, sel config.SelectedModel, onDelta func(string) error) (SpeedTestResult, error) {
	var result SpeedTestResult

	providerCfg, ok := c.cfg.Config().Providers.Get(sel.Provider)
	if !ok {
		return result, fmt.Errorf("provider %q is not configured", sel.Provider)
	}
	if err := c.refreshTokenIfExpired(ctx, providerCfg); err != nil {
		return result, err
	}

	model, err := c.buildModelFromSelection(ctx, sel, false)
	if err != nil {
		return result, err
	}
	// refreshTokenIfExpired may rebuild providers; read the current provider
	// config before merging call options.
	providerCfg, ok = c.cfg.Config().Providers.Get(sel.Provider)
	if !ok {
		return result, fmt.Errorf("provider %q is not configured", sel.Provider)
	}

	options, temp, topP, topK, freqPenalty, presPenalty := mergeCallOptions(model, providerCfg)
	maxTokens := speedTestMaxTokens
	if model.CatwalkCfg.DefaultMaxTokens > 0 && model.CatwalkCfg.DefaultMaxTokens < maxTokens {
		maxTokens = model.CatwalkCfg.DefaultMaxTokens
	}

	// 动作：发起无工具、无系统提示词的裸流式请求 → 结果：首字延迟和生成速度贴近渠道本身
	stream, err := model.Model.Stream(ctx, fantasy.Call{
		Prompt:           fantasy.Prompt{fantasy.NewUserMessage(speedTestPrompt)},
		MaxOutputTokens:  &maxTokens,
		Temperature:      temp,
		TopP:             topP,
		TopK:             callTopK(providerCfg, topK),
		PresencePenalty:  presPenalty,
		FrequencyPenalty: freqPenalty,
		ProviderOptions:  options,
		UserAgent:        userAgent,
	})
	if err != nil {
		return result, err
	}

	var streamErr error
	var writeErr error
	stream(func(part fantasy.StreamPart) bool {
		if err := ctx.Err(); err != nil {
			streamErr = err
			return false
		}
		switch part.Type {
		case fantasy.StreamPartTypeTextDelta:
			if part.Delta == "" {
				return true
			}
			if onDelta != nil {
				if err := onDelta(part.Delta); err != nil {
					writeErr = err
					return false
				}
			}
		case fantasy.StreamPartTypeFinish:
			if part.Usage.OutputTokens > 0 {
				result.OutputTokens = part.Usage.OutputTokens
			}
			result.FinishReason = string(part.FinishReason)
		case fantasy.StreamPartTypeError:
			if part.Error != nil {
				streamErr = part.Error
				return false
			}
		}
		return true
	})

	if writeErr != nil {
		return result, writeErr
	}
	if streamErr != nil {
		return result, streamErr
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	return result, nil
}

// SpeedTestPromptVersion reports the prompt version used by speed tests.
func SpeedTestPromptVersion() string {
	return speedTestPromptVersion
}
