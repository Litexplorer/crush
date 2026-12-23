package model

import (
	"reflect"
	"slices"
	"testing"

	"charm.land/x/nerdfont"
	"github.com/charmbracelet/crush/internal/lsp"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/crush/internal/workspace"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

// TestHeaderShowsDiagnosticSeverity covers the compact header's diagnostics:
// it renders each severity with its own glyph, the same way the sidebar
// renders each server, so a warning count never reads as an error count.
func TestHeaderShowsDiagnosticSeverity(t *testing.T) {
	// Not parallel: t.Setenv is process-wide, as is the nerdfont probe memo.
	t.Setenv(nerdfont.EnvVar, "false")
	nerdfont.Reset()
	t.Cleanup(nerdfont.Reset)
	u := newPrismTestUI()

	render := func(counts lsp.DiagnosticCounts) string {
		return ansi.Strip(renderHeaderDetails(u.com, u.session, counts, false, true, 120, nil, nil, "", 0, 0, 0))
	}

	warnings := render(lsp.DiagnosticCounts{Warning: 40})
	require.Contains(t, warnings, "W40")
	require.NotContains(t, warnings, "E40", "a warning count must not wear the error glyph")

	require.Contains(t, render(lsp.DiagnosticCounts{Error: 40}), "E40")
	require.NotContains(t, render(lsp.DiagnosticCounts{}), "E", "no diagnostics leaves no count in the header")
}

// TestLSPDiagnosticsIcons covers the LSP diagnostic counts shown in the
// sidebar: the Nerd Font severity glyphs render only when the terminal is
// expected to render them, and the E, W, I, and H letters remain the
// fallback otherwise.
func TestLSPDiagnosticsIcons(t *testing.T) {
	// Not parallel: t.Setenv is process-wide, as is the nerdfont probe memo.
	st := styles.CharmtonePantera()
	diagnostics := lsp.DiagnosticCounts{Error: 1, Warning: 2, Information: 3, Hint: 4}

	tests := []struct {
		name      string
		nerdFonts string
		want      string
	}{
		{
			name:      "glyphs with nerd font support",
			nerdFonts: "true",
			want: styles.LSPErrorIcon + "1 " +
				styles.LSPWarningIcon + "2 " +
				styles.LSPHintIcon + "4 " +
				styles.LSPInfoIcon + "3",
		},
		{
			name:      "letters without nerd font support",
			nerdFonts: "false",
			want:      "E1 W2 H4 I3",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(nerdfont.EnvVar, tt.nerdFonts)
			nerdfont.Reset()
			t.Cleanup(nerdfont.Reset)

			require.Equal(t, tt.want, ansi.Strip(lspDiagnostics(&st, diagnostics)))
		})
	}
}

func TestSortLSPsByActivation(t *testing.T) {
	t.Parallel()

	mk := func(name string, state lsp.ServerState) workspace.LSPClientInfo {
		return workspace.LSPClientInfo{Name: name, State: state}
	}

	tests := []struct {
		name string
		in   []workspace.LSPClientInfo
		want []string
	}{
		{
			name: "active states (Ready, Starting) sort before inactive",
			in: []workspace.LSPClientInfo{
				mk("zebra", lsp.StateUnstarted),
				mk("alpha", lsp.StateReady),
				mk("mango", lsp.StateStarting),
				mk("bravo", lsp.StateError),
			},
			want: []string{"alpha", "mango", "bravo", "zebra"},
		},
		{
			name: "active group sorted alphabetically by name",
			in: []workspace.LSPClientInfo{
				mk("gopls", lsp.StateReady),
				mk("rust-analyzer", lsp.StateReady),
				mk("tsserver", lsp.StateStarting),
			},
			want: []string{"gopls", "rust-analyzer", "tsserver"},
		},
		{
			name: "inactive group sorted alphabetically by name",
			in: []workspace.LSPClientInfo{
				mk("zulu", lsp.StateStopped),
				mk("alpha", lsp.StateUnstarted),
				mk("mike", lsp.StateDisabled),
				mk("bravo", lsp.StateError),
			},
			want: []string{"alpha", "bravo", "mike", "zulu"},
		},
		{
			name: "single active mixed with single inactive",
			in: []workspace.LSPClientInfo{
				mk("zulu", lsp.StateStopped),
				mk("alpha", lsp.StateReady),
			},
			want: []string{"alpha", "zulu"},
		},
		{
			name: "empty input",
			in:   nil,
			want: []string{},
		},
		{
			name: "all inactive group sorted alphabetically by name",
			in: []workspace.LSPClientInfo{
				mk("charlie", lsp.StateError),
				mk("alpha", lsp.StateUnstarted),
				mk("bravo", lsp.StateStopped),
			},
			want: []string{"alpha", "bravo", "charlie"},
		},
		{
			name: "Starting counts as active even without Ready",
			in: []workspace.LSPClientInfo{
				mk("alpha", lsp.StateError),
				mk("bravo", lsp.StateStarting),
			},
			want: []string{"bravo", "alpha"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := sortLSPs(slices.Values(tt.in))
			gotNames := make([]string, 0, len(got))
			for _, s := range got {
				gotNames = append(gotNames, s.Name)
			}
			if !reflect.DeepEqual(gotNames, tt.want) {
				t.Errorf("sortLSPs() order = %v, want %v", gotNames, tt.want)
			}
		})
	}
}
