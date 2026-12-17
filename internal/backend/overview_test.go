package backend

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/crush/internal/app"
	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/projects"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// newOverviewWorkspace creates a real sqlite-backed workspace under projectDir
// and registers both its live workspace and project entry.
func newOverviewWorkspace(t *testing.T, b *Backend, projectDir string, registerProject bool) (*Workspace, session.Service) {
	t.Helper()
	dataDir := filepath.Join(projectDir, ".crush")
	require.NoError(t, os.MkdirAll(projectDir, 0o755))
	conn, err := db.Connect(t.Context(), dataDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Release(dataDir) })

	q := db.New(conn)
	sessions := session.NewService(q, conn)
	messages := message.NewService(q)

	ws := &Workspace{
		ID:   uuid.New().String(),
		Path: projectDir,
		App:  &app.App{Sessions: sessions, Messages: messages},
	}
	InsertWorkspaceForTest(b, ws)
	SetWorkspaceShutdownFnForTest(ws, func() {})
	if registerProject {
		require.NoError(t, projects.Register(projectDir, dataDir))
	}
	return ws, sessions
}

// TestOverviewAggregatesAndDeletes verifies live and offline workspaces are
// aggregated by data directory, child sessions are excluded from counts, and
// the overview endpoints can list and delete sessions.
func TestOverviewAggregatesAndDeletes(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())

	b, _ := newTestBackend(t)
	liveDir := filepath.Join(t.TempDir(), "live")
	liveWs, liveSessions := newOverviewWorkspace(t, b, liveDir, true)
	liveDataDir := filepath.Join(liveDir, ".crush")
	conn, err := db.Connect(t.Context(), liveDataDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Release(liveDataDir) })
	messages := message.NewService(db.New(conn))

	top, err := liveSessions.Create(t.Context(), "old session")
	require.NoError(t, err)
	_, err = messages.Create(t.Context(), top.ID, message.CreateMessageParams{
		Role:  message.User,
		Parts: []message.ContentPart{message.TextContent{Text: "hello"}},
	})
	require.NoError(t, err)
	top, err = liveSessions.Get(t.Context(), top.ID)
	require.NoError(t, err)
	top.PromptTokens = 120
	top.CompletionTokens = 30
	top.TotalTokens = 150
	top.Cost = 0.25
	_, err = liveSessions.Save(t.Context(), top)
	require.NoError(t, err)

	// Subagent sessions point at a parent and must stay out of the overview
	// counts, while deleting the parent still removes them.
	child, err := liveSessions.CreateTaskSession(t.Context(), top.ID+"$$call", top.ID, "child")
	require.NoError(t, err)

	// Offline project: registered and has a database, but no live workspace.
	offlineDir := filepath.Join(t.TempDir(), "offline")
	offlineDataDir := filepath.Join(offlineDir, ".crush")
	require.NoError(t, os.MkdirAll(offlineDir, 0o755))
	offlineConn, err := db.Connect(t.Context(), offlineDataDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Release(offlineDataDir) })
	offlineSessions := session.NewService(db.New(offlineConn), offlineConn)
	offlineSession, err := offlineSessions.Create(t.Context(), "offline session")
	require.NoError(t, err)
	require.NoError(t, projects.Register(offlineDir, offlineDataDir))

	overview, err := b.Overview(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, 2, overview.Totals.Workspaces)
	require.Equal(t, 1, overview.Totals.LiveWorkspaces)
	require.Equal(t, int64(2), overview.Totals.Sessions)
	require.Equal(t, int64(1), overview.Totals.Messages)
	require.Equal(t, int64(150), overview.Totals.TotalTokens)
	require.InDelta(t, 0.25, overview.Totals.Cost, 0.0001)
	require.Greater(t, overview.Totals.SizeBytes, int64(0))
	require.Len(t, overview.OldestSessions, 1)

	foundLive := false
	for _, ws := range overview.Workspaces {
		if ws.Path == liveDir {
			require.True(t, ws.Live)
			require.Equal(t, int64(1), ws.SessionCount)
			require.Equal(t, int64(1), ws.MessageCount)
			require.Contains(t, ws.Paths, liveDir)
			foundLive = true
		}
		if ws.Path == offlineDir {
			require.False(t, ws.Live)
			require.Equal(t, int64(1), ws.SessionCount)
		}
	}
	require.True(t, foundLive)

	// Listing sessions for a live workspace path resolves the shared data dir.
	liveList, err := b.OverviewSessions(context.Background(), liveDir)
	require.NoError(t, err)
	require.Len(t, liveList, 1)
	require.Equal(t, top.ID, liveList[0].ID)

	// Deleting through the overview removes the top-level session and its
	// child session through the live workspace service.
	require.NoError(t, b.DeleteOverviewSession(context.Background(), liveDir, top.ID))
	_, err = liveSessions.Get(context.Background(), top.ID)
	require.Error(t, err)
	_, err = liveSessions.Get(context.Background(), child.ID)
	require.Error(t, err)

	// Offline deletion opens the project database directly.
	require.NoError(t, b.DeleteOverviewSession(context.Background(), offlineDir, offlineSession.ID))
	offlineList, err := b.OverviewSessions(context.Background(), offlineDir)
	require.NoError(t, err)
	require.Empty(t, offlineList)

	require.NotEmpty(t, liveWs.ID)
}

// TestOverviewTurnsAndDeleteEarliest verifies turn parsing skips report-only
// user messages, deleting the earliest turns removes whole message ranges,
// and at least one turn must remain.
func TestOverviewTurnsAndDeleteEarliest(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())

	b, _ := newTestBackend(t)
	liveDir := filepath.Join(t.TempDir(), "live")
	_, liveSessions := newOverviewWorkspace(t, b, liveDir, true)
	liveDataDir := filepath.Join(liveDir, ".crush")
	conn, err := db.Connect(t.Context(), liveDataDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Release(liveDataDir) })
	messages := message.NewService(db.New(conn))

	const sessionTitle = "turns"
	// Build 3 conversation turns with a report-only user message between
	// turn 1 and turn 2.
	text := func(s string) message.ContentPart { return message.TextContent{Text: s} }
	turnSession, err := liveSessions.Create(t.Context(), sessionTitle)
	require.NoError(t, err)
	turnSessionID := turnSession.ID
	createWithSession := func(role message.MessageRole, parts ...message.ContentPart) {
		_, createErr := messages.Create(t.Context(), turnSessionID, message.CreateMessageParams{Role: role, Parts: parts})
		require.NoError(t, createErr)
	}
	createWithSession(message.User, text("turn one"))
	createWithSession(message.Assistant, text("answer one"))
	createWithSession(message.User, message.SubAgentReport{Label: "sub", Output: "done"})
	createWithSession(message.User, text("turn two"))
	createWithSession(message.Assistant, text("answer two"))
	createWithSession(message.User, text("turn three"))
	createWithSession(message.Assistant, text("answer three"))

	turns, err := b.OverviewSessionTurns(context.Background(), liveDir, turnSessionID)
	require.NoError(t, err)
	require.Equal(t, sessionTitle, turns.Title)
	require.Equal(t, 3, turns.TurnCount)
	require.Len(t, turns.Turns, 3)
	require.Equal(t, "turn one", turns.Turns[0].Prompt)
	require.Equal(t, 3, turns.Turns[0].MessageCount, "report-only user message belongs to turn one")
	require.Equal(t, "turn two", turns.Turns[1].Prompt)
	require.Equal(t, 2, turns.Turns[1].MessageCount)
	require.Equal(t, "turn three", turns.Turns[2].Prompt)

	_, err = b.DeleteOverviewTurns(context.Background(), liveDir, turnSessionID, 0)
	require.Error(t, err)
	_, err = b.DeleteOverviewTurns(context.Background(), liveDir, turnSessionID, 3)
	require.Error(t, err)

	resp, err := b.DeleteOverviewTurns(context.Background(), liveDir, turnSessionID, 2)
	require.NoError(t, err)
	require.Equal(t, 5, resp.DeletedMessages)
	require.Equal(t, 1, resp.RemainingTurns)

	remaining, err := b.OverviewSessionTurns(context.Background(), liveDir, turnSessionID)
	require.NoError(t, err)
	require.Equal(t, 1, remaining.TurnCount)
	require.Equal(t, "turn three", remaining.Turns[0].Prompt)

	// Offline workspace: create a two-turn session in its database and delete
	// the earliest turn without any live workspace.
	offlineDir := filepath.Join(t.TempDir(), "offline-turns")
	offlineDataDir := filepath.Join(offlineDir, ".crush")
	require.NoError(t, os.MkdirAll(offlineDir, 0o755))
	offlineConn, err := db.Connect(t.Context(), offlineDataDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Release(offlineDataDir) })
	offlineSessions := session.NewService(db.New(offlineConn), offlineConn)
	offlineMessages := message.NewService(db.New(offlineConn))
	offlineSession, err := offlineSessions.Create(t.Context(), "offline turns")
	require.NoError(t, err)
	for _, msg := range []struct {
		role message.MessageRole
		text string
	}{
		{message.User, "first"},
		{message.Assistant, "first answer"},
		{message.User, "second"},
		{message.Assistant, "second answer"},
	} {
		_, createErr := offlineMessages.Create(t.Context(), offlineSession.ID, message.CreateMessageParams{
			Role:  msg.role,
			Parts: []message.ContentPart{message.TextContent{Text: msg.text}},
		})
		require.NoError(t, createErr)
	}
	require.NoError(t, projects.Register(offlineDir, offlineDataDir))

	offlineTurns, err := b.OverviewSessionTurns(context.Background(), offlineDir, offlineSession.ID)
	require.NoError(t, err)
	require.Equal(t, 2, offlineTurns.TurnCount)

	offlineResp, err := b.DeleteOverviewTurns(context.Background(), offlineDir, offlineSession.ID, 1)
	require.NoError(t, err)
	require.Equal(t, 2, offlineResp.DeletedMessages)
	require.Equal(t, 1, offlineResp.RemainingTurns)

	afterOffline, err := b.OverviewSessionTurns(context.Background(), offlineDir, offlineSession.ID)
	require.NoError(t, err)
	require.Equal(t, 1, afterOffline.TurnCount)
	require.Equal(t, "second", afterOffline.Turns[0].Prompt)
}
