package proto

// ModelSpeedTestRequest asks the server to run a real streaming completion for
// one provider/model pair. Provider is the workspace provider ID and Model is
// the model ID under that provider.
type ModelSpeedTestRequest struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// ModelSpeedTestEvent is one data event on the /model-speedtest SSE stream.
// Type is delta, done, or error. Delta events carry generated text; done may
// carry the provider-reported output token count and finish reason; backends
// that do not report usage leave OutputTokens zero for the client to estimate.
type ModelSpeedTestEvent struct {
	Type         string `json:"type"`
	Text         string `json:"text,omitempty"`
	OutputTokens int64  `json:"output_tokens,omitempty"`
	FinishReason string `json:"finish_reason,omitempty"`
	Message      string `json:"message,omitempty"`
}
