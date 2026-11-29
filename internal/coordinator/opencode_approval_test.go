package coordinator

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/0cv/herdr-mobile-relay/internal/protocol"
	"github.com/0cv/herdr-mobile-relay/internal/question"
)

// Minimal OpenCode dialog rows: margin, "┃" border, panel background, and
// a horizontal button row whose focused button has its own background.
func openCodeDialogRow(text string) string {
	return "\x1b[0m\x1b[48;2;10;10;10m  \x1b[0m\x1b[48;2;20;20;20m┃\x1b[0m\x1b[48;2;20;20;20m  " + text + "\x1b[0m"
}

func openCodeButtonRow(labels []string, focus int) string {
	row := "\x1b[0m\x1b[48;2;10;10;10m  \x1b[0m\x1b[48;2;20;20;20m┃\x1b[0m\x1b[48;2;30;30;30m  "
	for index, label := range labels {
		background := "\x1b[48;2;30;30;30m"
		if index == focus {
			background = "\x1b[48;2;245;167;66m"
		}
		row += "\x1b[0m" + background + " " + label + " " + "\x1b[0m\x1b[48;2;30;30;30m  "
	}
	return row + "    ⇆ select  enter confirm\x1b[0m"
}

func openCodePermissionScreen() string {
	return strings.Join([]string{
		openCodeDialogRow("△ Permission required"),
		openCodeDialogRow("  ← Access external directory ~/.local/state/example"),
		openCodeDialogRow(""),
		openCodeButtonRow([]string{"Allow once", "Allow always", "Reject"}, 0),
	}, "\n")
}

func openCodeAlwaysAllowScreen() string {
	return strings.Join([]string{
		openCodeDialogRow("△ Always allow"),
		openCodeDialogRow("This will allow the following patterns until OpenCode is restarted"),
		openCodeDialogRow("- /root/.local/state/example/*"),
		openCodeDialogRow(""),
		openCodeButtonRow([]string{"Confirm", "Cancel"}, 0),
	}, "\n")
}

func commitOpenCodeDialog(t *testing.T, state *State, screen string) question.Classification {
	t.Helper()
	classification := question.Classify(screen, "opencode")
	if classification.Kind != question.AttentionApproval {
		t.Fatalf("screen was not an approval: %+v", classification)
	}
	state.CommitInventory([]*AgentState{{
		PaneID: "pane-1", Agent: "opencode", Status: "blocked",
		AttentionKind:       question.AttentionApproval,
		Prompt:              classification.Prompt,
		Command:             classification.Command,
		Options:             append([]string(nil), classification.Options...),
		ApprovalFingerprint: question.ApprovalFingerprint(classification),
	}}, state.RevisionCounter())
	return classification
}

// OpenCode asks to confirm "Allow always" in a second dialog while the pane
// stays blocked under the same event; both answers must be dispatched.
func TestOpenCodeFollowUpApprovalUnderSameBlockedEvent(t *testing.T) {
	client := newFakeBackend()
	state := NewState(testLogger())
	d := newTestDispatcher(t, client, state)

	respond := func(requestID string, index int, total int) *CommandResult {
		fingerprint, choice := approvalIdentity(t, d, "pane-1", index)
		return d.Handle(context.Background(), protocol.Inbound{
			Type:                "respond",
			RequestID:           requestID,
			PaneID:              "pane-1",
			EventID:             blockedEventID(t, d, "pane-1"),
			ApprovalFingerprint: fingerprint,
			Choice:              choice,
			Index:               intPtr(index),
			Total:               intPtr(total),
		})
	}

	client.update(func(b *fakeBackend) { b.contents["pane-1"] = openCodePermissionScreen() })
	commitOpenCodeDialog(t, state, openCodePermissionScreen())
	firstEvent := blockedEventID(t, d, "pane-1")
	if result := respond("allow-always", 1, 3); !result.OK || result.Phase != "accepted" {
		t.Fatalf("allow always result = %+v", result)
	}

	client.update(func(b *fakeBackend) { b.contents["pane-1"] = openCodeAlwaysAllowScreen() })
	commitOpenCodeDialog(t, state, openCodeAlwaysAllowScreen())
	if blockedEventID(t, d, "pane-1") != firstEvent {
		t.Fatal("test precondition: follow-up dialog should share the blocked event")
	}
	if result := respond("confirm", 0, 2); !result.OK || result.Phase != "accepted" {
		t.Fatalf("confirm result = %+v", result)
	}

	want := []fakeCall{
		{Method: "SendKeys", Args: []any{"pane-1", []string{"Right", "Enter"}}},
		{Method: "SendKeys", Args: []any{"pane-1", []string{"Enter"}}},
	}
	if got := client.callsTo("SendKeys"); !reflect.DeepEqual(got, want) {
		t.Fatalf("expected Right Enter then Enter, got: %+v", got)
	}
}

// "Cancel" on the "Always allow" confirmation redraws the original permission
// under the same blocked event; answering it again must dispatch new keys.
func TestOpenCodeRedrawnPermissionCanBeAnsweredAgain(t *testing.T) {
	client := newFakeBackend()
	state := NewState(testLogger())
	d := newTestDispatcher(t, client, state)
	respond := func(requestID string, index, total int) *CommandResult {
		fingerprint, choice := approvalIdentity(t, d, "pane-1", index)
		return d.Handle(context.Background(), protocol.Inbound{
			Type: "respond", RequestID: requestID, PaneID: "pane-1",
			EventID: blockedEventID(t, d, "pane-1"), ApprovalFingerprint: fingerprint,
			Choice: choice, Index: intPtr(index), Total: intPtr(total),
		})
	}
	show := func(screen string) {
		client.update(func(b *fakeBackend) { b.contents["pane-1"] = screen })
		commitOpenCodeDialog(t, state, screen)
	}

	show(openCodePermissionScreen())
	if result := respond("always", 1, 3); !result.OK || result.Phase != "accepted" {
		t.Fatalf("allow always = %+v", result)
	}
	show(openCodeAlwaysAllowScreen())
	if result := respond("cancel", 1, 2); !result.OK || result.Phase != "accepted" {
		t.Fatalf("cancel = %+v", result)
	}
	show(openCodePermissionScreen())
	if result := respond("reject", 2, 3); !result.OK || result.Phase != "accepted" {
		t.Fatalf("answer after redraw = %+v", result)
	}

	want := []fakeCall{
		{Method: "SendKeys", Args: []any{"pane-1", []string{"Right", "Enter"}}},
		{Method: "SendKeys", Args: []any{"pane-1", []string{"Right", "Enter"}}},
		{Method: "SendKeys", Args: []any{"pane-1", []string{"Right", "Right", "Enter"}}},
	}
	if got := client.callsTo("SendKeys"); !reflect.DeepEqual(got, want) {
		t.Fatalf("expected three answers including reject after redraw, got: %+v", got)
	}
}

func TestOpenCodeProbeApprovalNavigation(t *testing.T) {
	reject := strings.Join([]string{
		openCodeDialogRow("△ Reject permission"),
		openCodeDialogRow("Tell the agent what to do instead"),
		openCodeDialogRow("enter confirm  esc cancel"),
	}, "\n")
	for _, test := range []struct {
		name   string
		screen string
		index  int
		keys   []string
	}{
		{"allow always", openCodePermissionScreen(), 1, []string{"Right", "Enter"}},
		{"cancel confirmation", openCodeAlwaysAllowScreen(), 1, []string{"Right", "Enter"}},
		{"reject", reject, 0, []string{"Enter"}},
		{"back", reject, 1, []string{"Escape"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			d, client, agent := newPromotedDispatcher(t, test.screen, "opencode")
			if !agent.StrictAttention {
				t.Fatal("approval was not promoted by the strict idle probe")
			}
			if result := d.Handle(t.Context(), probeResponse(agent, test.index)); !result.OK || result.Phase != "accepted" {
				t.Fatalf("strict approval = %+v", result)
			}
			want := []fakeCall{{Method: "SendKeys", Args: []any{"pane", test.keys}}}
			if got := client.callsTo("SendKeys"); !reflect.DeepEqual(got, want) {
				t.Fatalf("approval navigation = %+v, want %+v", got, want)
			}
			if client.count("ReadPaneVisible") != 1 || client.count("ReadPane") != 0 {
				t.Fatalf("strict approval did not revalidate the visible screen: %+v", client.recorded())
			}
		})
	}
}
