package server

import (
	"net/http"
	"strconv"
	"strings"
)

// handleGetOverview returns aggregate workspace and session statistics across
// every remembered project and live workspace.
func (c *controllerV1) handleGetOverview(w http.ResponseWriter, r *http.Request) {
	oldestLimit := 30
	if raw := strings.TrimSpace(r.URL.Query().Get("oldest_limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			oldestLimit = n
		}
	}
	overview, err := c.backend.Overview(r.Context(), oldestLimit)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	jsonEncode(w, overview)
}

// handleGetOverviewSessions lists the top-level sessions of one workspace
// identified by any of its remembered project or live workspace paths.
func (c *controllerV1) handleGetOverviewSessions(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		jsonError(w, http.StatusBadRequest, "path is required")
		return
	}
	sessions, err := c.backend.OverviewSessions(r.Context(), path)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	jsonEncode(w, sessions)
}

// handleDeleteOverviewSession deletes a session from a workspace identified
// by path, whether that workspace is live or offline.
func (c *controllerV1) handleDeleteOverviewSession(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		jsonError(w, http.StatusBadRequest, "path is required")
		return
	}
	if err := c.backend.DeleteOverviewSession(r.Context(), path, r.PathValue("sid")); err != nil {
		c.handleError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// handleGetOverviewSessionTurns lists the conversation turns of a session so
// the overview can show what clearing the earliest turns would remove.
func (c *controllerV1) handleGetOverviewSessionTurns(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		jsonError(w, http.StatusBadRequest, "path is required")
		return
	}
	turns, err := c.backend.OverviewSessionTurns(r.Context(), path, r.PathValue("sid"))
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	jsonEncode(w, turns)
}

// handleDeleteOverviewSessionTurns deletes the earliest count conversation
// turns of a session, live or offline.
func (c *controllerV1) handleDeleteOverviewSessionTurns(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		jsonError(w, http.StatusBadRequest, "path is required")
		return
	}
	count, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("count")))
	if err != nil || count <= 0 {
		jsonError(w, http.StatusBadRequest, "count must be a positive integer")
		return
	}
	resp, err := c.backend.DeleteOverviewTurns(r.Context(), path, r.PathValue("sid"), count)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	jsonEncode(w, resp)
}
