package server

import (
	"net/http"
	"strconv"

	"github.com/charmbracelet/crush/internal/proto"
)

// defaultFilesLimit is how many paths a request without a limit gets.
const defaultFilesLimit = 100

// handleGetWorkspaceFiles serves /v1/workspaces/{id}/files.
//
// Two clients share this path with different payloads:
//   - the TUI and clients in client/server mode send query/limit and receive
//     a []string of project paths (the original upstream contract);
//   - the web UI sends path/depth and receives []proto.FileEntry.
//
// The path/depth mode is selected when either query parameter is present,
// so parameterless requests keep the upstream behavior.
func (c *controllerV1) handleGetWorkspaceFiles(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	if params.Has("path") || params.Has("depth") {
		c.handleGetWorkspaceFileEntries(w, r)
		return
	}

	limit := defaultFilesLimit
	if v := params.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			jsonError(w, http.StatusBadRequest, "limit must be a positive integer")
			return
		}
		limit = min(n, proto.MaxListedFiles)
	}
	files, err := c.backend.ListFiles(r.PathValue("id"), params.Get("query"), limit)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	jsonEncode(w, files)
}

// handleGetWorkspaceFileEntries lists files and directories under the
// workspace working directory for the web UI's @ mention file picker.
func (c *controllerV1) handleGetWorkspaceFileEntries(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	dir := r.URL.Query().Get("path")
	depth := 1
	if raw := r.URL.Query().Get("depth"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 1 {
			depth = parsed
		}
	}
	entries, err := c.backend.ListWorkspaceFiles(id, dir, depth)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	jsonEncode(w, entries)
}
