package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/stretchr/testify/require"
)

// newSpeedTestCoordinator builds a coordinator backed by a mock openai-compat
// provider pointed at srv.URL.
func newSpeedTestCoordinator(t *testing.T, srvURL string) *coordinator {
	t.Helper()
	env := testEnv(t)
	crushJSON := fmt.Sprintf(`{
  "options": {"disable_default_providers": true, "disable_provider_auto_update": true},
  "providers": {"mock": {"id": "mock", "name": "Mock", "type": "openai-compat",
    "base_url": %q, "api_key": "k",
    "models": [{"id": "mock-model", "name": "Mock", "context_window": 200000, "default_max_tokens": 8192}]}},
  "models": {"large": {"provider": "mock", "model": "mock-model"},
             "small": {"provider": "mock", "model": "mock-model"}}
}`, srvURL)
	require.NoError(t, os.WriteFile(filepath.Join(env.workingDir, "crush.json"), []byte(crushJSON), 0o644))
	cfg, err := config.Init(t.Context(), env.workingDir, "", false)
	require.NoError(t, err)
	return &coordinator{cfg: cfg}
}

func TestSpeedTestModelStreamsTextAndUsage(t *testing.T) {
	t.Parallel()

	const chunk = `{"id":"c","object":"chat.completion.chunk","created":0,"model":"mock-model","choices":[{"index":0,"delta":%s,"finish_reason":%s}]}`
	bodies := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies <- string(body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: "+chunk+"\n\n", `{"role":"assistant","content":"你好"}`, "null")
		fmt.Fprintf(w, "data: "+chunk+"\n\n", `{"content":"世界"}`, `"stop"`)
		fmt.Fprint(w, `data: {"id":"c","object":"chat.completion.chunk","created":0,"model":"mock-model","choices":[],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)

	coord := newSpeedTestCoordinator(t, srv.URL)
	var deltas []string
	result, err := coord.SpeedTestModel(t.Context(), config.SelectedModel{Provider: "mock", Model: "mock-model"}, func(text string) error {
		deltas = append(deltas, text)
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, "你好世界", strings.Join(deltas, ""))
	require.Equal(t, int64(2), result.OutputTokens)
	require.Equal(t, "stop", result.FinishReason)

	body := <-bodies
	require.Contains(t, body, "3000")
	require.Contains(t, body, `"stream":true`)
	require.NotContains(t, body, `"tools"`, "speed test must not send tools")
}

func TestSpeedTestModelStopsWhenDeltaWriterFails(t *testing.T) {
	t.Parallel()

	const chunk = `{"id":"c","object":"chat.completion.chunk","created":0,"model":"mock-model","choices":[{"index":0,"delta":%s,"finish_reason":%s}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: "+chunk+"\n\n", `{"role":"assistant","content":"one"}`, "null")
		fmt.Fprintf(w, "data: "+chunk+"\n\n", `{"content":"two"}`, `"stop"`)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)

	coord := newSpeedTestCoordinator(t, srv.URL)
	writeErr := errors.New("client gone")
	var calls int
	_, err := coord.SpeedTestModel(t.Context(), config.SelectedModel{Provider: "mock", Model: "mock-model"}, func(string) error {
		calls++
		return writeErr
	})
	require.ErrorIs(t, err, writeErr)
	require.Equal(t, 1, calls, "the stream must stop after the callback fails")
}

func TestSpeedTestModelRejectsUnknownProvider(t *testing.T) {
	t.Parallel()

	coord := newSpeedTestCoordinator(t, "http://127.0.0.1:1")
	_, err := coord.SpeedTestModel(t.Context(), config.SelectedModel{Provider: "missing", Model: "m"}, func(string) error {
		return nil
	})
	require.ErrorContains(t, err, "not configured")
}

func TestSpeedTestModelPropagatesUpstreamError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key","type":"authentication_error"}}`))
	}))
	t.Cleanup(srv.Close)

	coord := newSpeedTestCoordinator(t, srv.URL)
	_, err := coord.SpeedTestModel(context.Background(), config.SelectedModel{Provider: "mock", Model: "mock-model"}, nil)
	require.Error(t, err)
}
