package backend

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/projects"
	"github.com/charmbracelet/crush/internal/proto"
	"github.com/charmbracelet/crush/internal/session"
)

// overviewGroup collects every remembered project path that shares one data
// directory, together with a live workspace id when one is running on it.
type overviewGroup struct {
	dataDir      string
	primaryPath  string
	paths        []string
	live         bool
	workspaceID  string
	lastAccessed int64
}

// overviewData is what one workspace data directory contributes to the
// overview. Sessions holds every top-level session in that database.
type overviewData struct {
	sessionCount  int64
	messageCount  int64
	totalTokens   int64
	cost          float64
	lastActive    int64
	oldestCreated int64
	oldestUpdated int64
	sessions      []proto.OverviewSession
	err           string
}

// Overview aggregates workspace and session statistics across live workspaces
// and remembered projects. oldestLimit caps the oldest sessions returned.
func (b *Backend) Overview(ctx context.Context, oldestLimit int) (proto.Overview, error) {
	if oldestLimit <= 0 {
		oldestLimit = 30
	}
	if oldestLimit > 200 {
		oldestLimit = 200
	}

	groups := make(map[string]*overviewGroup)
	addPath := func(g *overviewGroup, path string) {
		if path == "" {
			return
		}
		for _, existing := range g.paths {
			if existing == path {
				return
			}
		}
		g.paths = append(g.paths, path)
	}
	getGroup := func(dataDir, path string) *overviewGroup {
		g, ok := groups[dataDir]
		if !ok {
			g = &overviewGroup{dataDir: dataDir, primaryPath: path}
			groups[dataDir] = g
		}
		return g
	}

	liveCount := 0
	for _, ws := range b.workspaces.Seq2() {
		if ws == nil {
			continue
		}
		dataDir := workspaceDataDir(ws)
		if dataDir == "" {
			continue
		}
		// 同一个 dataDir 可能被多个存活工作区共用（嵌套目录项目），仍按唯一目录聚合
		g := getGroup(dataDir, ws.Path)
		if g.workspaceID == "" {
			g.workspaceID = ws.ID
			g.primaryPath = ws.Path
		}
		g.live = true
		addPath(g, ws.Path)
		liveCount++
	}

	saved, err := projects.List()
	if err != nil {
		return proto.Overview{}, fmt.Errorf("failed to list projects: %w", err)
	}
	for _, p := range saved {
		dataDir := canonicalDataDir(p.DataDir)
		if dataDir == "" {
			continue
		}
		g := getGroup(dataDir, p.Path)
		addPath(g, p.Path)
		if g.primaryPath == "" {
			g.primaryPath = p.Path
		}
		if ts := p.LastAccessed.Unix(); ts > g.lastAccessed {
			g.lastAccessed = ts
		}
	}

	out := proto.Overview{
		SampledAt:      time.Now().Unix(),
		Workspaces:     make([]proto.OverviewWorkspace, 0, len(groups)),
		OldestSessions: []proto.OverviewSession{},
	}
	var allSessions []proto.OverviewSession
	for _, g := range groups {
		data := b.readOverviewData(ctx, g.dataDir)
		ws := proto.OverviewWorkspace{
			Path:            g.primaryPath,
			Paths:           g.paths,
			DataDir:         g.dataDir,
			Live:            g.live,
			WorkspaceID:     g.workspaceID,
			SessionCount:    data.sessionCount,
			MessageCount:    data.messageCount,
			TotalTokens:     data.totalTokens,
			Cost:            data.cost,
			SizeBytes:       dirSize(g.dataDir),
			LastActive:      data.lastActive,
			LastAccessed:    g.lastAccessed,
			OldestSessionAt: data.oldestCreated,
			Error:           data.err,
		}
		for i := range data.sessions {
			data.sessions[i].Path = g.primaryPath
			data.sessions[i].DataDir = g.dataDir
		}
		allSessions = append(allSessions, data.sessions...)
		out.Workspaces = append(out.Workspaces, ws)

		out.Totals.Workspaces++
		out.Totals.Sessions += data.sessionCount
		out.Totals.Messages += data.messageCount
		out.Totals.TotalTokens += data.totalTokens
		out.Totals.Cost += data.cost
		out.Totals.SizeBytes += ws.SizeBytes
	}
	out.Totals.LiveWorkspaces = liveCount

	sort.SliceStable(out.Workspaces, func(i, j int) bool {
		a, b := out.Workspaces[i], out.Workspaces[j]
		if a.Live != b.Live {
			return a.Live
		}
		if a.LastActive != b.LastActive {
			return a.LastActive > b.LastActive
		}
		if a.LastAccessed != b.LastAccessed {
			return a.LastAccessed > b.LastAccessed
		}
		return a.Path < b.Path
	})

	sort.SliceStable(allSessions, func(i, j int) bool {
		if allSessions[i].UpdatedAt != allSessions[j].UpdatedAt {
			return allSessions[i].UpdatedAt < allSessions[j].UpdatedAt
		}
		if allSessions[i].CreatedAt != allSessions[j].CreatedAt {
			return allSessions[i].CreatedAt < allSessions[j].CreatedAt
		}
		return allSessions[i].ID < allSessions[j].ID
	})
	if len(allSessions) > oldestLimit {
		allSessions = allSessions[:oldestLimit]
	}
	out.OldestSessions = allSessions
	return out, nil
}

// OverviewSessions lists the top-level sessions of one workspace, oldest last
// activity first. path may be any remembered project path or live workspace
// path; they are resolved to the shared data directory.
func (b *Backend) OverviewSessions(ctx context.Context, path string) ([]proto.OverviewSession, error) {
	dataDir, primary, _, err := b.resolveOverviewPath(path)
	if err != nil {
		return nil, err
	}
	data := b.readOverviewData(ctx, dataDir)
	sessions := make([]proto.OverviewSession, 0, len(data.sessions))
	for _, s := range data.sessions {
		s.Path = primary
		s.DataDir = dataDir
		sessions = append(sessions, s)
	}
	return sessions, nil
}

// DeleteOverviewSession removes one top-level session (and its descendant
// subagent sessions) from a workspace identified by path. Live workspaces
// delete through their session service so events reach connected clients;
// offline projects delete straight from their database.
func (b *Backend) DeleteOverviewSession(ctx context.Context, path, sessionID string) error {
	dataDir, _, liveID, err := b.resolveOverviewPath(path)
	if err != nil {
		return err
	}
	if liveID != "" {
		return b.DeleteSession(ctx, liveID, sessionID)
	}
	dbPath := filepath.Join(dataDir, "crush.db")
	if _, err := os.Stat(dbPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: workspace has no session database: %s", ErrWorkspaceNotFound, path)
		}
		return err
	}
	conn, err := db.Connect(ctx, dataDir)
	if err != nil {
		return fmt.Errorf("failed to open workspace database: %w", err)
	}
	defer func() { _ = db.Release(dataDir) }()
	svc := session.NewService(db.New(conn), conn)
	return svc.Delete(ctx, sessionID)
}

// workspaceDataDir returns the canonical data directory of a live workspace.
func workspaceDataDir(ws *Workspace) string {
	if ws == nil {
		return ""
	}
	if ws.Cfg != nil {
		if cfg := ws.Cfg.Config(); cfg != nil && cfg.Options != nil && cfg.Options.DataDirectory != "" {
			return canonicalDataDir(cfg.Options.DataDirectory)
		}
	}
	if ws.Path != "" {
		return canonicalDataDir(filepath.Join(ws.Path, ".crush"))
	}
	return ""
}

// canonicalDataDir turns a data directory path into an absolute clean path so
// projects with different spellings share one overview group.
func canonicalDataDir(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return filepath.Clean(abs)
}

// samePath compares two paths after cleaning and absolutising them.
func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	return errA == nil && errB == nil && filepath.Clean(absA) == filepath.Clean(absB)
}

// resolveOverviewPath maps a project or workspace path to its canonical data
// directory, a display path, and the id of a live workspace on that data
// directory when one exists.
func (b *Backend) resolveOverviewPath(path string) (dataDir, primary, liveID string, err error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", "", "", fmt.Errorf("%w: path is required", ErrWorkspaceNotFound)
	}
	for _, ws := range b.workspaces.Seq2() {
		if ws == nil || !samePath(ws.Path, path) {
			continue
		}
		return workspaceDataDir(ws), ws.Path, ws.ID, nil
	}
	saved, listErr := projects.List()
	if listErr != nil {
		return "", "", "", fmt.Errorf("failed to list projects: %w", listErr)
	}
	for _, p := range saved {
		if !samePath(p.Path, path) {
			continue
		}
		dd := canonicalDataDir(p.DataDir)
		if dd == "" {
			return "", "", "", fmt.Errorf("%w: %s", ErrWorkspaceNotFound, path)
		}
		// 共享同一 dataDir 的存活工作区优先走在线删除，保证 SSE 与会话状态同步
		for _, ws := range b.workspaces.Seq2() {
			if ws != nil && workspaceDataDir(ws) == dd {
				return dd, ws.Path, ws.ID, nil
			}
		}
		return dd, p.Path, "", nil
	}
	return "", "", "", fmt.Errorf("%w: %s", ErrWorkspaceNotFound, path)
}

// readOverviewData reads session statistics and top-level sessions from one
// workspace database. A missing database is an empty workspace, not an error.
func (b *Backend) readOverviewData(ctx context.Context, dataDir string) overviewData {
	var out overviewData
	conn, err := db.OpenReadOnly(dataDir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			out.err = err.Error()
		}
		return out
	}
	defer conn.Close()
	// 只读连接不抢写锁；短暂 busy 时等待正在进行的 checkpoint 结束
	_, _ = conn.ExecContext(ctx, "PRAGMA busy_timeout = 3000")

	tokenExpr := "COALESCE(total_tokens, prompt_tokens + completion_tokens)"
	hasTotalTokens, colErr := tableHasColumn(ctx, conn, "sessions", "total_tokens")
	if colErr != nil {
		out.err = colErr.Error()
		return out
	}
	if !hasTotalTokens {
		tokenExpr = "prompt_tokens + completion_tokens"
	}

	aggQuery := fmt.Sprintf(`
		SELECT COUNT(*),
		       COALESCE(SUM(message_count), 0),
		       COALESCE(SUM(%s), 0),
		       COALESCE(SUM(cost), 0),
		       COALESCE(MAX(updated_at), 0),
		       COALESCE(MIN(created_at), 0),
		       COALESCE(MIN(updated_at), 0)
		FROM sessions
		WHERE parent_session_id IS NULL OR parent_session_id = ''`, tokenExpr)
	if err := conn.QueryRowContext(ctx, aggQuery).Scan(
		&out.sessionCount,
		&out.messageCount,
		&out.totalTokens,
		&out.cost,
		&out.lastActive,
		&out.oldestCreated,
		&out.oldestUpdated,
	); err != nil {
		out.err = err.Error()
		return out
	}

	listQuery := fmt.Sprintf(`
		SELECT id, COALESCE(title, ''), COALESCE(message_count, 0),
		       COALESCE(%s, 0), COALESCE(cost, 0),
		       COALESCE(created_at, 0), COALESCE(updated_at, 0)
		FROM sessions
		WHERE parent_session_id IS NULL OR parent_session_id = ''
		ORDER BY updated_at ASC, created_at ASC, id ASC`, tokenExpr)
	rows, err := conn.QueryContext(ctx, listQuery)
	if err != nil {
		out.err = err.Error()
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var s proto.OverviewSession
		if err := rows.Scan(&s.ID, &s.Title, &s.MessageCount, &s.TotalTokens, &s.Cost, &s.CreatedAt, &s.UpdatedAt); err != nil {
			out.err = err.Error()
			return out
		}
		out.sessions = append(out.sessions, s)
	}
	if err := rows.Err(); err != nil {
		out.err = err.Error()
	}
	return out
}

// tableHasColumn reports whether table has the named column.
func tableHasColumn(ctx context.Context, conn *sql.DB, table, column string) (bool, error) {
	rows, err := conn.QueryContext(ctx, fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid        int
			name       string
			colType    string
			notNull    int
			defaultV   sql.NullString
			primaryKey int
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &defaultV, &primaryKey); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// dirSize sums regular file sizes under dir. Missing directories report zero.
func dirSize(dir string) int64 {
	if dir == "" {
		return 0
	}
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return nil
		}
		if info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// overviewMessageRow is the lightweight projection of one message used to
// split a session into conversation turns.
type overviewMessageRow struct {
	id        string
	role      string
	createdAt int64
	updatedAt int64
	parts     string
}

// overviewTurnPlan holds the parsed turns and the message index positions of
// each prompt so a delete can remove a contiguous prefix range.
type overviewTurnPlan struct {
	turns       []proto.OverviewTurn
	promptIndex []int
	rows        []overviewMessageRow
}

// OverviewSessionTurns lists the conversation turns of one session, earliest
// first. Report-only user messages and hidden context messages do not start a
// turn of their own.
func (b *Backend) OverviewSessionTurns(ctx context.Context, path, sessionID string) (proto.OverviewTurns, error) {
	dataDir, _, _, err := b.resolveOverviewPath(path)
	if err != nil {
		return proto.OverviewTurns{}, err
	}
	title, rows, err := readOverviewSessionRows(ctx, dataDir, sessionID)
	if err != nil {
		return proto.OverviewTurns{}, err
	}
	plan := buildOverviewTurnPlan(rows)
	return proto.OverviewTurns{
		SessionID: sessionID,
		Title:     title,
		TurnCount: len(plan.turns),
		Turns:     plan.turns,
	}, nil
}

// DeleteOverviewTurns deletes the earliest count conversation turns of a
// session, keeping at least one turn. It works for both live and offline
// workspaces, publishing message deletion events when the workspace is live.
func (b *Backend) DeleteOverviewTurns(ctx context.Context, path, sessionID string, count int) (proto.OverviewDeleteTurnsResponse, error) {
	if count <= 0 {
		return proto.OverviewDeleteTurnsResponse{}, fmt.Errorf("count must be at least 1")
	}
	dataDir, _, liveID, err := b.resolveOverviewPath(path)
	if err != nil {
		return proto.OverviewDeleteTurnsResponse{}, err
	}
	_, rows, err := readOverviewSessionRows(ctx, dataDir, sessionID)
	if err != nil {
		return proto.OverviewDeleteTurnsResponse{}, err
	}
	plan := buildOverviewTurnPlan(rows)
	if len(plan.turns) == 0 {
		return proto.OverviewDeleteTurnsResponse{}, fmt.Errorf("session has no conversation turns")
	}
	if count >= len(plan.turns) {
		return proto.OverviewDeleteTurnsResponse{}, fmt.Errorf(
			"cannot delete all %d turns; keep at least one turn or delete the session instead", len(plan.turns))
	}
	start := plan.promptIndex[0]
	end := plan.promptIndex[count]
	ids := make([]string, 0, end-start)
	for _, row := range plan.rows[start:end] {
		ids = append(ids, row.id)
	}

	if liveID != "" {
		ws, err := b.GetWorkspace(liveID)
		if err != nil {
			return proto.OverviewDeleteTurnsResponse{}, err
		}
		if ws.App == nil || ws.Messages == nil {
			return proto.OverviewDeleteTurnsResponse{}, fmt.Errorf("workspace has no message store")
		}
		if err := ws.Messages.FlushAll(ctx); err != nil {
			return proto.OverviewDeleteTurnsResponse{}, err
		}
		for _, id := range ids {
			if err := ws.Messages.Delete(ctx, id); err != nil {
				return proto.OverviewDeleteTurnsResponse{}, fmt.Errorf("delete message %s: %w", id, err)
			}
		}
	} else {
		conn, err := db.Connect(ctx, dataDir)
		if err != nil {
			return proto.OverviewDeleteTurnsResponse{}, fmt.Errorf("failed to open workspace database: %w", err)
		}
		svc := message.NewService(db.New(conn))
		for _, id := range ids {
			if err := svc.Delete(ctx, id); err != nil {
				_ = db.Release(dataDir)
				return proto.OverviewDeleteTurnsResponse{}, fmt.Errorf("delete message %s: %w", id, err)
			}
		}
		_ = db.Release(dataDir)
	}

	return proto.OverviewDeleteTurnsResponse{
		DeletedMessages: len(ids),
		RemainingTurns:  len(plan.turns) - count,
	}, nil
}

// readOverviewSessionRows reads a session's title and its messages in display
// order, loading full parts only for user messages that may start a turn.
func readOverviewSessionRows(ctx context.Context, dataDir, sessionID string) (string, []overviewMessageRow, error) {
	conn, err := db.OpenReadOnly(dataDir)
	if err != nil {
		return "", nil, fmt.Errorf("failed to open workspace database: %w", err)
	}
	defer conn.Close()
	_, _ = conn.ExecContext(ctx, "PRAGMA busy_timeout = 3000")

	var title string
	if err := conn.QueryRowContext(ctx, "SELECT COALESCE(title, '') FROM sessions WHERE id = ?", sessionID).Scan(&title); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil, fmt.Errorf("%w: session %s", ErrWorkspaceNotFound, sessionID)
		}
		return "", nil, err
	}

	rows, err := conn.QueryContext(ctx, `
		SELECT id, role, COALESCE(created_at, 0), COALESCE(updated_at, 0),
		       CASE WHEN role = 'user' THEN parts ELSE '' END
		FROM messages
		WHERE session_id = ?
		ORDER BY created_at ASC, rowid ASC`, sessionID)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	var out []overviewMessageRow
	for rows.Next() {
		var row overviewMessageRow
		if err := rows.Scan(&row.id, &row.role, &row.createdAt, &row.updatedAt, &row.parts); err != nil {
			return "", nil, err
		}
		out = append(out, row)
	}
	return title, out, rows.Err()
}

// buildOverviewTurnPlan splits the message rows into turns starting at visible
// user prompts. Report-only user messages, hidden text and finish parts do not
// count as prompts.
func buildOverviewTurnPlan(rows []overviewMessageRow) overviewTurnPlan {
	plan := overviewTurnPlan{rows: rows}
	var prompts []string
	for i, row := range rows {
		if row.role != "user" {
			continue
		}
		prompt, ok := parseOverviewTurnPrompt(row.parts)
		if !ok {
			continue
		}
		plan.promptIndex = append(plan.promptIndex, i)
		prompts = append(prompts, prompt)
	}
	plan.turns = make([]proto.OverviewTurn, 0, len(plan.promptIndex))
	for t, idx := range plan.promptIndex {
		end := len(rows)
		if t+1 < len(plan.promptIndex) {
			end = plan.promptIndex[t+1]
		}
		updated := rows[idx].updatedAt
		if end > idx {
			updated = rows[end-1].updatedAt
		}
		plan.turns = append(plan.turns, proto.OverviewTurn{
			Index:        t + 1,
			AnchorID:     rows[idx].id,
			Prompt:       prompts[t],
			MessageCount: end - idx,
			CreatedAt:    rows[idx].createdAt,
			UpdatedAt:    updated,
		})
	}
	return plan
}

// parseOverviewTurnPrompt reports whether a user message starts a
// conversation turn and returns its single-line preview.
const overviewPromptPreviewRunes = 160

func parseOverviewTurnPrompt(raw string) (string, bool) {
	if strings.TrimSpace(raw) == "" {
		return "", false
	}
	var parts []struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &parts); err != nil {
		return "", false
	}
	var texts []string
	hasAttachment := false
	for _, part := range parts {
		switch part.Type {
		case "text":
			var data struct {
				Text   string `json:"text"`
				Hidden bool   `json:"hidden"`
			}
			if err := json.Unmarshal(part.Data, &data); err == nil && !data.Hidden && strings.TrimSpace(data.Text) != "" {
				texts = append(texts, data.Text)
			}
		case "binary", "image_url":
			hasAttachment = true
		}
	}
	if len(texts) == 0 {
		if hasAttachment {
			return "[attachment]", true
		}
		return "", false
	}
	preview := strings.Join(strings.Fields(strings.Join(texts, " ")), " ")
	runes := []rune(preview)
	if len(runes) > overviewPromptPreviewRunes {
		preview = string(runes[:overviewPromptPreviewRunes]) + "…"
	}
	return preview, true
}
