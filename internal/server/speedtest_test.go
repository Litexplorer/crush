package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"charm.land/catwalk/v3/pkg/catwalk"
	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/app"
	"github.com/charmbracelet/crush/internal/backend"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/csync"
	"github.com/charmbracelet/crush/internal/proto"
	"github.com/stretchr/testify/require"
)

// speedTestFakeCoordinator implements only SpeedTestModel; the embedded nil
// Coordinator satisfies the rest of the interface for type assertions.
type speedTestFakeCoordinator struct {
	agent.Coordinator
	delta  string
	result agent.SpeedTestResult
	err    error
	gotSel config.SelectedModel
}

func (c *speedTestFakeCoordinator) SpeedTestModel(_ context.Context, sel config.SelectedModel, onDelta func(string) error) (agent.SpeedTestResult, error) {
	c.gotSel = sel
	if c.err != nil {
		return c.result, c.err
	}
	if err := onDelta(c.delta); err != nil {
		return c.result, err
	}
	return c.result, nil
}

func installSpeedTestWorkspace(t *testing.T, c *controllerV1, coord agent.Coordinator) *backend.Workspace {
	t.Helper()
	ws := installSyntheticWorkspace(t, c)
	providers := csync.NewMap[string, config.ProviderConfig]()
	providers.Set("mock", config.ProviderConfig{
		ID:     "mock",
		Name:   "Mock",
		Models: []catwalk.Model{{ID: "mock-model", Name: "Mock Model"}},
	})
	ws.Cfg = config.NewTestStore(&config.Config{Providers: providers})
	ws.App = &app.App{AgentCoordinator: coord}
	return ws
}

func speedTestRequest(t *testing.T, wsID string, body proto.ModelSpeedTestRequest) *http.Request {
	t.Helper()
	data, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/workspaces/"+wsID+"/model-speedtest", bytes.NewReader(data))
	req.SetPathValue("id", wsID)
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestPostWorkspaceModelSpeedTestStreamsSSE(t *testing.T) {
	t.Parallel()
	coord := &speedTestFakeCoordinator{
		delta:  "hello",
		result: agent.SpeedTestResult{OutputTokens: 12, FinishReason: "stop"},
	}
	c := newTestController()
	ws := installSpeedTestWorkspace(t, c, coord)

	rec := httptest.NewRecorder()
	c.handlePostWorkspaceModelSpeedTest(rec, speedTestRequest(t, ws.ID, proto.ModelSpeedTestRequest{Provider: "mock", Model: "mock-model"}))

	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Header().Get("Content-Type"), "text/event-stream")
	require.Contains(t, rec.Body.String(), `"type":"delta"`)
	require.Contains(t, rec.Body.String(), `"text":"hello"`)
	require.Contains(t, rec.Body.String(), `"type":"done"`)
	require.Contains(t, rec.Body.String(), `"output_tokens":12`)
	require.Equal(t, config.SelectedModel{Provider: "mock", Model: "mock-model"}, coord.gotSel)
}

func TestPostWorkspaceModelSpeedTestRejectsInvalidModel(t *testing.T) {
	t.Parallel()
	c := newTestController()
	ws := installSpeedTestWorkspace(t, c, nil)

	rec := httptest.NewRecorder()
	c.handlePostWorkspaceModelSpeedTest(rec, speedTestRequest(t, ws.ID, proto.ModelSpeedTestRequest{Provider: "mock", Model: "missing"}))

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "model")
}

func TestPostWorkspaceModelSpeedTestUnknownWorkspace(t *testing.T) {
	t.Parallel()
	c := newTestController()
	rec := httptest.NewRecorder()
	c.handlePostWorkspaceModelSpeedTest(rec, speedTestRequest(t, "missing", proto.ModelSpeedTestRequest{Provider: "mock", Model: "mock-model"}))

	require.Equal(t, http.StatusNotFound, rec.Code)
}
