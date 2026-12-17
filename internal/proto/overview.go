package proto

// Overview is the response for GET /v1/overview: aggregate storage and usage
// statistics across every remembered project and live workspace, plus the
// oldest top-level sessions across all of them.
type Overview struct {
	SampledAt      int64               `json:"sampled_at"`
	Totals         OverviewTotals      `json:"totals"`
	Workspaces     []OverviewWorkspace `json:"workspaces"`
	OldestSessions []OverviewSession   `json:"oldest_sessions"`
}

// OverviewTotals sums every unique workspace data directory once.
type OverviewTotals struct {
	Workspaces     int     `json:"workspaces"`
	LiveWorkspaces int     `json:"live_workspaces"`
	Sessions       int64   `json:"sessions"`
	Messages       int64   `json:"messages"`
	TotalTokens    int64   `json:"total_tokens"`
	Cost           float64 `json:"cost"`
	SizeBytes      int64   `json:"size_bytes"`
}

// OverviewWorkspace describes one workspace (or project sharing a data
// directory) and its storage and session usage.
type OverviewWorkspace struct {
	// Path is the primary display path; Paths lists every remembered project
	// path that resolves to the same data directory.
	Path            string   `json:"path"`
	Paths           []string `json:"paths,omitempty"`
	DataDir         string   `json:"data_dir"`
	Live            bool     `json:"live"`
	WorkspaceID     string   `json:"workspace_id,omitempty"`
	SessionCount    int64    `json:"session_count"`
	MessageCount    int64    `json:"message_count"`
	TotalTokens     int64    `json:"total_tokens"`
	Cost            float64  `json:"cost"`
	SizeBytes       int64    `json:"size_bytes"`
	LastActive      int64    `json:"last_active,omitempty"`
	LastAccessed    int64    `json:"last_accessed,omitempty"`
	OldestSessionAt int64    `json:"oldest_session_at,omitempty"`
	Error           string   `json:"error,omitempty"`
}

// OverviewSession describes one top-level session for the overview lists.
type OverviewSession struct {
	ID           string  `json:"id"`
	Title        string  `json:"title"`
	Path         string  `json:"path"`
	DataDir      string  `json:"data_dir"`
	MessageCount int64   `json:"message_count"`
	TotalTokens  int64   `json:"total_tokens"`
	Cost         float64 `json:"cost"`
	CreatedAt    int64   `json:"created_at"`
	UpdatedAt    int64   `json:"updated_at"`
}

// OverviewTurn describes one conversation turn inside a session: the user
// prompt that starts it plus every message up to the next prompt.
type OverviewTurn struct {
	Index        int    `json:"index"`
	AnchorID     string `json:"anchor_id"`
	Prompt       string `json:"prompt"`
	MessageCount int    `json:"message_count"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
}

// OverviewTurns is the response for GET /v1/overview/sessions/{sid}/turns.
type OverviewTurns struct {
	SessionID string         `json:"session_id"`
	Title     string         `json:"title"`
	TurnCount int            `json:"turn_count"`
	Turns     []OverviewTurn `json:"turns"`
}

// OverviewDeleteTurnsResponse reports what deleting the earliest turns left
// behind.
type OverviewDeleteTurnsResponse struct {
	DeletedMessages int `json:"deleted_messages"`
	RemainingTurns  int `json:"remaining_turns"`
}
