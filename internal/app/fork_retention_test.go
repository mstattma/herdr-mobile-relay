package app

import (
	"slices"
	"testing"

	"github.com/0cv/herdr-mobile-relay/internal/coordinator"
	"github.com/0cv/herdr-mobile-relay/internal/protocol"
)

func TestOpenCodePaneReadsKeepVisiblePhysicalRows(t *testing.T) {
	for _, format := range []string{"ansi", "text"} {
		for _, mode := range []string{"read", "watch"} {
			t.Run(format+"/"+mode, func(t *testing.T) {
				e := newFrameEnv(t, &coordinator.AgentState{
					PaneID: "pane-1", Agent: "opencode", TerminalID: "terminal-1",
					ServerSessionID: protocol.PrimaryServerSessionID, Status: "working",
				})
				const content = "physical row one\n  physical row two\n"
				e.backend.content = content
				e.server.historyM.Merge("pane-1", "old full-screen repaint\n")
				var response map[string]any
				if mode == "read" {
					response = e.exchange(t, map[string]any{
						"type": "read_pane", "format": format, "lines": 200,
						"terminal_columns": 50, "terminal_rows": 12,
					})
				} else {
					response, _ = e.server.readPaneWatchFrame(&paneWatch{
						client: e.client, paneID: "pane-1", format: format, lines: 200, ctx: t.Context(),
					})
				}
				if response["content"] != content {
					t.Fatalf("physical rows changed: %#v", response)
				}
				want := "ReadPaneVisible pane-1 lines=200 format=" + format
				if got := e.backend.called("Read"); !slices.Equal(got, []string{want}) {
					t.Fatalf("reads = %v, want %s", got, want)
				}
			})
		}
	}
}

func TestForkActionsRejectUnauthenticatedFrames(t *testing.T) {
	for _, action := range []string{"get_session_details", "cycle_agent"} {
		t.Run(action, func(t *testing.T) {
			e := newFrameEnv(t)
			response := e.exchange(t, map[string]any{"type": action, "target": e.target(t, "pane-1")})
			if apiError := apiErrorOf(t, response); apiError["code"] != protocol.ErrorReaderDenied {
				t.Fatalf("unauthenticated %s response = %#v", action, response)
			}
			if calls := e.backend.called(""); len(calls) != 0 {
				t.Fatalf("unauthenticated action reached backend: %v", calls)
			}
		})
	}
}
