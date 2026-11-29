import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { tick } from 'svelte';
import ConversationHistory from '$components/ConversationHistory.svelte';
import * as cache from '$lib/conversation-cache';
import { relayStore } from '$lib/store';
import { targetRefForAgent } from '$lib/resource-id';
import { securityState } from '$lib/security';
import type { Agent, ConversationPage } from '$lib/types';
import { deferred } from '../support/relay';

const agent: Agent = {
  relay_id: 'start', relay_label: 'Start', raw_pane_id: 'pane', pane_id: 'start::pane',
  server_session_id: 'primary', terminal_id: 'terminal', generation: 1,
  agent_session_id: '', agent: 'opencode', status: 'idle', conversation_history_available: false,
};

beforeEach(() => {
  securityState.update((state) => ({ ...state, locked: false }));
  vi.spyOn(performance, 'now').mockReturnValue(100_000);
  relayStore.connections.set(new Map([[agent.relay_id, {
    status: 'connected', capabilities: ['conversation_history'], inventory: { state: 'ready', stale: false },
  }]] as never));
  vi.spyOn(relayStore, 'readPane').mockImplementation(() => {});
  vi.spyOn(relayStore, 'getConversationHistory').mockResolvedValue({ available: true, reason: '', entries: [], hasMore: false, total: 0 });
  vi.spyOn(relayStore, 'getConversationUpdates').mockImplementation(() => { throw new Error('Unexpected subscription'); });
  vi.spyOn(cache, 'getConversationPreview');
  vi.spyOn(cache, 'putConversationPreview');
  vi.spyOn(relayStore, 'sendToAgent').mockResolvedValue({ type: 'command_result', request_id: 'prompt', ok: true });
});

afterEach(() => {
  relayStore.connections.set(new Map());
  securityState.update((state) => ({ ...state, locked: false }));
  vi.restoreAllMocks();
});

describe('sessionless OpenCode conversation', () => {
  it('shows a real start state without history requests, subscriptions, cache, or a fake successful page', async () => {
    const onInitialPage = vi.fn();
    const ondetails = vi.fn();
    render(ConversationHistory, { agent, onInitialPage, ondetails });
    expect(screen.getByText('No conversation started yet.')).toBeVisible();
    expect(screen.getByLabelText('Prompt')).toHaveAttribute('placeholder', 'Type your first prompt…');
    await waitFor(() => expect(relayStore.readPane).toHaveBeenCalledWith(agent, true, 30));
    expect(relayStore.getConversationHistory).not.toHaveBeenCalled();
    expect(relayStore.getConversationUpdates).not.toHaveBeenCalled();
    expect(cache.getConversationPreview).not.toHaveBeenCalled();
    expect(cache.putConversationPreview).not.toHaveBeenCalled();
    expect(onInitialPage).not.toHaveBeenCalled();
    const details = screen.getByRole('button', { name: 'Session details' });
    expect(details).toHaveAttribute('aria-haspopup', 'dialog');
    await fireEvent.click(details);
    expect(ondetails).toHaveBeenCalledOnce();
  });

  it('keeps guarded submission and does not raw-send when the native agent is not ready', async () => {
    vi.mocked(relayStore.sendToAgent).mockRejectedValue(Object.assign(new Error('agent_not_ready'), { data: { not_started: true } }));
    const view = render(ConversationHistory, { agent });
    await fireEvent.input(screen.getByLabelText('Prompt'), { target: { value: 'first prompt' } });
    expect(screen.getByRole('button', { name: 'Send prompt' })).toBeDisabled();
    await view.rerender({ frame: {
      paneId: agent.pane_id, content: 'Ask anything', format: 'plain', target: targetRefForAgent(agent),
      inputTarget: targetRefForAgent(agent), noEcho: false, receivedAt: 100_000, readStartedAt: 100_000,
    } });
    await fireEvent.click(screen.getByRole('button', { name: 'Send prompt' }));
    await waitFor(() => expect(screen.getByLabelText('Prompt')).toHaveValue('first prompt'));
    expect(relayStore.sendToAgent).toHaveBeenCalledExactlyOnceWith(agent, { type: 'submit_prompt', text: 'first prompt' });
  });

  it('loads only the discovered native target and retains unavailable-history fallback', async () => {
    vi.mocked(relayStore.getConversationHistory).mockResolvedValue({ available: false, reason: 'Native history missing', entries: [], hasMore: false, total: 0 });
    const onInitialPage = vi.fn();
    const view = render(ConversationHistory, { agent, onInitialPage });
    const discovered = { ...agent, generation: 2, agent_session_id: 'native-session', conversation_history_available: true };
    await view.rerender({ agent: discovered });
    await waitFor(() => expect(onInitialPage).toHaveBeenCalledWith(expect.objectContaining({ available: false })));
    expect(relayStore.getConversationHistory).toHaveBeenCalledExactlyOnceWith(discovered, expect.anything());
    expect(screen.queryByText('No conversation started yet.')).not.toBeInTheDocument();
    expect(screen.getByText('Native history missing')).toBeVisible();
  });

  it('does not present an existing session error as a new conversation', async () => {
    vi.mocked(relayStore.getConversationHistory).mockRejectedValue(new Error('History read failed'));
    const onInitialPage = vi.fn();
    render(ConversationHistory, { agent: { ...agent, agent_session_id: 'existing-session' }, onInitialPage });
    await waitFor(() => expect(screen.getByText('History read failed')).toBeVisible());
    expect(screen.queryByText('No conversation started yet.')).not.toBeInTheDocument();
    expect(onInitialPage).not.toHaveBeenCalled();
  });

  it.each(['hidden', 'locked'] as const)('pauses newly discovered history when the app becomes %s', async (state) => {
    const pending = deferred<ConversationPage>();
    vi.mocked(relayStore.getConversationHistory).mockReturnValueOnce(pending.promise);
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    const onInitialPage = vi.fn();
    const view = render(ConversationHistory, { agent, onInitialPage });
    const discovered = { ...agent, agent_session_id: 'native-session', conversation_history_available: true };
    await view.rerender({ agent: discovered });
    expect(relayStore.getConversationHistory).toHaveBeenCalledOnce();
    const signal = vi.mocked(relayStore.getConversationHistory).mock.calls[0][1]?.signal;
    expect(signal?.aborted).toBe(false);
    if (state === 'hidden') {
      visibility.mockReturnValue('hidden');
      await fireEvent(document, new Event('visibilitychange'));
    } else {
      securityState.update((current) => ({ ...current, locked: true }));
      await tick();
    }
    expect(signal?.aborted).toBe(true);
    pending.resolve({ available: false, reason: 'Stale response', entries: [], hasMore: false, total: 0 });
    await pending.promise;
    await tick();
    expect(onInitialPage).not.toHaveBeenCalled();
    if (state === 'hidden') {
      visibility.mockReturnValue('visible');
      await fireEvent(document, new Event('visibilitychange'));
    } else {
      securityState.update((current) => ({ ...current, locked: false }));
      await tick();
    }
    await waitFor(() => expect(onInitialPage).toHaveBeenCalledOnce());
    expect(relayStore.getConversationHistory).toHaveBeenCalledTimes(2);
    expect(relayStore.getConversationHistory).toHaveBeenLastCalledWith(discovered, expect.anything());
    expect(screen.queryByText('Stale response')).not.toBeInTheDocument();
  });
});
