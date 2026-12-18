package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/charmbracelet/crush/internal/app"
	"github.com/charmbracelet/crush/internal/backend"
	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/proto"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// buildMessageWorkspace wires a workspace backed by a real sqlite database so
// the message search and turn deletion handlers run against real services.
func buildMessageWorkspace(t *testing.T) (*controllerV1, *backend.Workspace) {
	t.Helper()
	conn, err := db.Connect(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	q := db.New(conn)
	sessions := session.NewService(q, conn)
	messages := message.NewService(q)

	b := backend.New(context.Background(), nil, "", nil)
	a := app.NewForTest(t.Context())
	t.Cleanup(a.ShutdownForTest)
	a.Sessions = sessions
	a.Messages = messages
	ws := &backend.Workspace{
		ID:   uuid.New().String(),
		Path: t.TempDir(),
		App:  a,
	}
	backend.InsertWorkspaceForTest(b, ws)
	backend.SetWorkspaceShutdownFnForTest(ws, func() {})

	s := &Server{backend: b}
	return &controllerV1{backend: b, server: s}, ws
}

// TestMessageSearchEndpoint verifies the HTTP search endpoint returns the
// matching message with its session title.
func TestMessageSearchEndpoint(t *testing.T) {
	t.Parallel()
	c, ws := buildMessageWorkspace(t)

	session, err := ws.App.Sessions.Create(t.Context(), "Search Session")
	require.NoError(t, err)
	_, err = ws.App.Messages.Create(t.Context(), session.ID, message.CreateMessageParams{
		Role:  message.User,
		Parts: []message.ContentPart{message.TextContent{Text: "find the needle in this haystack"}},
	})
	require.NoError(t, err)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/workspaces/"+ws.ID+"/messages/search?q=needle&limit=5", nil)
	req.SetPathValue("id", ws.ID)
	rec := httptest.NewRecorder()
	c.handleGetWorkspaceMessageSearch(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var results []proto.MessageSearchResult
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&results))
	require.Len(t, results, 1)
	require.Equal(t, "Search Session", results[0].SessionTitle)
	require.Equal(t, proto.User, results[0].Message.Role)
}

// TestDeleteTurnEndpoint verifies deleting a turn removes the anchor turn's
// messages and keeps the following turn.
func TestDeleteTurnEndpoint(t *testing.T) {
	t.Parallel()
	c, ws := buildMessageWorkspace(t)

	session, err := ws.App.Sessions.Create(t.Context(), "Turn Session")
	require.NoError(t, err)
	first, err := ws.App.Messages.Create(t.Context(), session.ID, message.CreateMessageParams{
		Role:  message.User,
		Parts: []message.ContentPart{message.TextContent{Text: "first question"}},
	})
	require.NoError(t, err)
	reply, err := ws.App.Messages.Create(t.Context(), session.ID, message.CreateMessageParams{
		Role:  message.Assistant,
		Parts: []message.ContentPart{message.TextContent{Text: "first answer"}},
	})
	require.NoError(t, err)
	second, err := ws.App.Messages.Create(t.Context(), session.ID, message.CreateMessageParams{
		Role:  message.User,
		Parts: []message.ContentPart{message.TextContent{Text: "second question"}},
	})
	require.NoError(t, err)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/v1/workspaces/"+ws.ID+"/agent/sessions/"+session.ID+"/messages/"+first.ID, nil)
	req.SetPathValue("id", ws.ID)
	req.SetPathValue("sid", session.ID)
	req.SetPathValue("mid", first.ID)
	rec := httptest.NewRecorder()
	c.handleDeleteWorkspaceAgentSessionMessageTurn(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var resp proto.DeleteTurnResponse
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&resp))
	require.ElementsMatch(t, []string{first.ID, reply.ID}, resp.MessageIDs)

	remaining, err := ws.App.Messages.List(t.Context(), session.ID)
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	require.Equal(t, second.ID, remaining[0].ID)
}
