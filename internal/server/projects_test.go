package server

import (
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/projects"
	"github.com/stretchr/testify/require"
)

// TestProjects checks the projects Crush was used in are listed as `crush
// projects` lists them: the latest first, open or not, and even when the
// folder is gone.
func TestProjects(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())
	c := newTestController()
	c.server.installHandler()
	list := func() string {
		rec := request(t, c, http.MethodGet, "/v1/projects", "")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		return rec.Body.String()
	}
	require.JSONEq(t, `[]`, list())

	here, gone := t.TempDir(), filepath.Join(t.TempDir(), "gone")
	require.NoError(t, projects.Register(here, "here.crush"))
	require.NoError(t, projects.Register(gone, "gone.crush"))
	stored, err := projects.List()
	require.NoError(t, err)
	project := func(path, dataDir string, used time.Time) string {
		return fmt.Sprintf(`{"path": %q, "data_dir": %q, "last_accessed": %q}`, path, dataDir, used.Format(time.RFC3339Nano))
	}
	require.JSONEq(t, "["+project(gone, "gone.crush", stored[0].LastAccessed)+","+project(here, "here.crush", stored[1].LastAccessed)+"]", list())
}

// TestDeleteProject covers the fork's DELETE /v1/projects endpoint, which
// forgets a project from the remembered list without touching its data dir.
func TestDeleteProject(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())

	const projectPath = "/tmp/crush-projects-endpoint-delete"
	require.NoError(t, projects.Register(projectPath, projectPath+"/.crush"))

	c := newTestController()
	c.server.installHandler()

	rec := request(t, c, http.MethodDelete, "/v1/projects", "")
	require.Equal(t, http.StatusBadRequest, rec.Code)

	target := "/v1/projects?path=" + url.QueryEscape(projectPath)
	rec = request(t, c, http.MethodDelete, target, "")
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	list, err := projects.List()
	require.NoError(t, err)
	require.Empty(t, list)
}
