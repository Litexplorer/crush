package proto

import "encoding/json"

// TerminalExecRequest asks the server to run one interactive terminal action
// in this process. Web clients use it to answer terminal calls because a
// browser cannot open a shell on the user's machine.
type TerminalExecRequest struct {
	SessionID  string          `json:"session_id"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	Op         string          `json:"op"`
	Params     json.RawMessage `json:"params,omitempty"`
}

// TerminalExecResponse is the outcome of a [TerminalExecRequest].
type TerminalExecResponse struct {
	Content  string `json:"content"`
	Metadata string `json:"metadata,omitempty"`
	IsError  bool   `json:"is_error,omitempty"`
}
