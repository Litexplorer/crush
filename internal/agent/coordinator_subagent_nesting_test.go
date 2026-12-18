package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/crush/internal/agent/tools/mcp"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/stretchr/testify/require"
)

// TestSubAgentToolListExcludesAgentTool is a regression test for a runaway
// goroutine/CPU bug: the TUI pegged every core (thousands of goroutines all
// queued on one mutex) because the task sub-agent was allowed to spawn
// further task sub-agents.
//
// buildAgent kicks off its tool-list build on the readiness errgroup, and
// buildTools gated the `agent` tool on agent.AllowedTools alone, without
// consulting isSubAgent. agentTool builds a *task* agent, and that task
// agent's tool build passes through the same gate, so the moment the task
// allowlist contains "agent" the build recurses asynchronously without
// bound. Upstream only avoids this by accident: its task agent uses a
// read-only allowlist that happens not to contain "agent".
//
// The contract asserted here is explicit: a sub-agent's tool list never
// contains the agent tool, whatever its allowlist says.
func TestSubAgentToolListExcludesAgentTool(t *testing.T) {
	env := testEnv(t)

	crushJSON := `{
  "options": {"disable_default_providers": true, "disable_provider_auto_update": true},
  "providers": {"mock": {"id": "mock", "name": "Mock", "type": "openai",
    "base_url": "http://127.0.0.1:9/v1", "api_key": "test-key",
    "models": [{"id": "mock-model", "name": "Mock", "context_window": 8192, "default_max_tokens": 128}]}},
  "models": {"large": {"provider": "mock", "model": "mock-model"},
             "small": {"provider": "mock", "model": "mock-model"}}
}`
	require.NoError(t, os.WriteFile(filepath.Join(env.workingDir, "crush.json"), []byte(crushJSON), 0o644))

	cfg, err := config.Init(t.Context(), env.workingDir, "", false)
	require.NoError(t, err)
	cfg.SetupAgents()

	coord := &coordinator{
		cfg:         cfg,
		sessions:    env.sessions,
		messages:    env.messages,
		permissions: env.permissions,
		history:     env.history,
		filetracker: *env.filetracker,
		mcp:         mcp.NewManager(cfg),
	}

	// 前置条件：主 agent 的 allowlist 里确实带着委托类工具，否则这条断言无从谈起。
	coderCfg := cfg.Config().Agents[config.AgentCoder]
	require.Contains(t, coderCfg.AllowedTools, AgentToolName,
		"precondition: the coder allowlist carries the agent tool")

	// 拿主 agent 的配置按「子 agent」构建：委托类工具必须被剥掉，
	// 否则子 agent 会无限套娃。
	list, err := coord.buildTools(context.Background(), coderCfg, true, Model{})
	require.NoError(t, err)

	delegation := []string{AgentToolName, AgentDispatchToolName, AgentSendToolName, AgentStatusToolName, AgentStopToolName}
	for _, tool := range list {
		require.NotContains(t, delegation, tool.Info().Name,
			"a sub-agent must not be offered a delegation tool: it would spawn sub-agents without bound")
	}
}
