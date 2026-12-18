package proto

// Session represents a session in the proto layer.
//
// IsBusy is computed on read (it is not persisted with the session) and
// reflects whether an agent run is currently in flight for this session.
// It is populated by REST handlers in internal/server/proto.go from the
// workspace's AgentCoordinator. The Session SSE event path does not set
// it, since SSE consumers can compute presence from other agent signals.
//
// AttachedClients counts the number of clients currently viewing this
// session — i.e. entries in the workspace's clients map whose
// currentSessionID equals this session's ID and which have at least one
// live SSE stream. Hold-only clients (streams == 0) do not contribute.
// Like IsBusy, it is computed on read by REST handlers.
//
// Subtitle is the opening line of the session's first user message, shown
// under the title in session lists so a row is recognisable before opening it.
// REST handlers populate it and omit it when the session has no prompt.
type Session struct {
	ID               string `json:"id"`
	ParentSessionID  string `json:"parent_session_id"`
	Title            string `json:"title"`
	MessageCount     int64  `json:"message_count"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
	// EstimatedUsage marks usage counts the server could not measure and
	// reconstructed from the transcript.
	EstimatedUsage bool `json:"estimated_usage,omitempty"`
	// Prompt cache accounting summed over the session. CacheHitRate is not
	// sent: clients derive it from CacheReadTokens over the hit+miss sum so
	// the ratio stays inspectable.
	CacheReadTokens     int64   `json:"cache_read_tokens"`
	CacheWriteTokens    int64   `json:"cache_write_tokens"`
	UncachedInputTokens int64   `json:"uncached_input_tokens"`
	SummaryMessageID    string  `json:"summary_message_id"`
	Subtitle            string  `json:"subtitle,omitempty"`
	Cost                float64 `json:"cost"`
	Todos               []Todo  `json:"todos,omitempty"`
	Channel             string  `json:"channel,omitempty"`
	CreatedAt           int64   `json:"created_at"`
	UpdatedAt           int64   `json:"updated_at"`
	IsBusy              bool    `json:"is_busy"`
	AttachedClients     int     `json:"attached_clients"`
}

// SessionTitleRequest is the body of the rename endpoint. Only the title is
// carried so a rename cannot overwrite usage counters, todos or cost.
type SessionTitleRequest struct {
	Title string `json:"title"`
}

// SessionRename is the body of PUT /workspaces/{id}/sessions/{sid}.
type SessionRename struct {
	Title string `json:"title"`
}

// Todo represents a single todo entry on a session in the proto layer.
type Todo struct {
	Content    string `json:"content"`
	Status     string `json:"status"`
	ActiveForm string `json:"active_form"`
	Parent     string `json:"parent,omitempty"`
}
