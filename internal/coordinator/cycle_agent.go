package coordinator

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/0cv/herdr-mobile-relay/internal/herdr"
	"github.com/0cv/herdr-mobile-relay/internal/noecho"
	"github.com/0cv/herdr-mobile-relay/internal/protocol"
	"github.com/0cv/herdr-mobile-relay/internal/question"
)

func CycleAgentEligible(agent *AgentState) bool {
	if agent == nil || !strings.EqualFold(strings.TrimSpace(agent.Agent), "opencode") || agent.Interaction != nil || agent.ProbePending || len(agent.Options) != 0 {
		return false
	}
	if agent.AttentionKind != "" && agent.AttentionKind != question.AttentionChat {
		return false
	}
	// Native agent.cycle changes the next submission's selection, not the
	// in-flight request. Working is safe when the normal prompt is revalidated.
	return agent.Status == "idle" || agent.Status == "done" || agent.Status == "working" || agent.Status == "blocked" && agent.AttentionKind == question.AttentionChat
}

func (d *Dispatcher) HandleCycleAgent(ctx context.Context, inbound protocol.Inbound, admitted func()) *CommandResult {
	const action = "cycle_agent"
	if admitted != nil {
		admitted = sync.OnceFunc(admitted)
		defer admitted()
	}
	reject := func() *CommandResult {
		return &CommandResult{RequestID: inbound.RequestID, Action: action, PaneID: inbound.PaneID, Phase: "not_started", Error: "Agent cycling requires a current normal OpenCode prompt"}
	}
	if inbound.Invalid || inbound.Type != action || inbound.PaneID == "" || inbound.Target == nil {
		return reject()
	}
	raw := inbound.Raw
	if len(raw) == 0 {
		var err error
		raw, err = json.Marshal(inbound)
		if err != nil {
			return reject()
		}
	}
	var message map[string]json.RawMessage
	if json.Unmarshal(raw, &message) != nil || message == nil {
		return reject()
	}
	for key := range message {
		switch key {
		case "type", "protocol", "request_id", "action_id", "target", "pane_id", "server_session_id", "client_id":
		default:
			return reject()
		}
	}
	current := func() error {
		agent, exists := d.state.Agent(inbound.PaneID)
		if !exists || !d.state.InventoryReady() || !CycleAgentEligible(agent) {
			return ErrPaneReplaced
		}
		server := agent.ServerSessionID
		if server == "" {
			server = "primary"
		}
		target := inbound.Target
		if target.PaneID != agent.PaneID || target.ServerSessionID != server || target.TerminalID == "" || target.TerminalID != agent.TerminalID || target.Generation != agent.Generation || target.AgentSessionID != agent.SessionID {
			return ErrPaneReplaced
		}
		return nil
	}
	ctx = herdr.WithDispatchCheck(ctx, current)
	if herdr.CheckDispatch(ctx) != nil {
		return reject()
	}
	receivedAt := inbound.ReceivedAt
	if receivedAt.IsZero() {
		receivedAt = time.Now()
	}
	req := d.newCommandRequest(receivedAt, inbound.RequestID, inbound.PaneID, inbound, admitted)
	req.receipt = CommandID(inbound.ReceiptSequence)
	return d.schedule(ctx, req, ScheduleOptions{Command: d.command(req, action, commandDeadline)}, EffectFunc(func(effectCtx context.Context, token WorkerToken) EffectResult {
		if herdr.CheckDispatch(effectCtx) != nil {
			return EffectResult{Result: reject()}
		}
		read, err := d.herdr.ReadPaneVisible(effectCtx, inbound.PaneID, 200, "text")
		if err != nil || read.Truncated || !question.OpenCodeCyclePrompt(string(read.Content)) {
			return EffectResult{Result: reject()}
		}
		if _, secret := noecho.Match(string(read.Content)); secret || herdr.CheckDispatch(effectCtx) != nil {
			return EffectResult{Result: reject()}
		}
		// No requested mode or phone key is forwarded. The native UI owns the
		// mode transition; a successful send does not identify the selected mode.
		if err := d.herdr.SendKeys(effectCtx, inbound.PaneID, []string{"Tab"}); err != nil {
			if errors.Is(err, ErrPaneReplaced) {
				return EffectResult{Result: reject()}
			}
			return EffectResult{Result: d.failErr(inbound.RequestID, action, inbound.PaneID, err)}
		}
		d.activities.record(action, "completed", "Agent cycle key sent", inbound.PaneID, inbound.RequestID)
		return EffectResult{Result: &CommandResult{RequestID: inbound.RequestID, Action: action, PaneID: inbound.PaneID, OK: true, Phase: "sent", Data: map[string]any{"sent": true}}}
	}))
}
