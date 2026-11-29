import { expect, test } from '@playwright/test';
import { captureClipboard, copiedText } from '../support/journey-device';
import { commands, connectFedora, lastCommand, reply, replyToPaneRead, server, setAutoCommands, setConversationFixture } from '../support/journey-relay';

test('conversation toolbar stacks provenance below details and keeps search usable', async ({ page }, testInfo) => {
  await connectFedora(page, { capabilities: ['conversation_history'] });
  await setConversationFixture(page, {
    entries: [
      { id: 'toolbar-user', timestamp: '', role: 'user', text: 'Start the example' },
      { id: 'toolbar-answer', timestamp: '', role: 'assistant', text: 'Findable response' },
    ],
    total: 2, capabilities: { source: 'recorded_history', active_branch: false },
  });
  await server(page, 0, {
    type: 'agents', agents: [{
      pane_id: 'w1:p1', status: 'idle', project: 'Toolbar fixture', agent: 'opencode',
      session_name: 'Toolbar fixture', agent_session_id: 'ses_toolbar_fixture',
      conversation_history_available: true,
    }],
  });
  await page.getByRole('button', { name: 'Open Toolbar fixture on Fedora' }).click();
  const toolbar = page.locator('.conversation-toolbar');
  const details = toolbar.getByRole('button', { name: 'Session details', exact: true });
  await expect(details).toHaveClass(/button-secondary/);
  await expect(details).toHaveAttribute('aria-haspopup', 'dialog');
  const warning = toolbar.locator('.conversation-branch-trust');
  const search = toolbar.getByRole('searchbox', { name: 'Search loaded conversation' });
  await expect(warning).toBeVisible();
  for (const size of ['compact', 'regular', 'large']) {
    await page.evaluate(value => { document.documentElement.dataset.interfaceSize = value; }, size);
    for (const width of [320, 412, 1100]) {
      await page.setViewportSize({ width, height: 850 });
      await expect.poll(async () => {
        const [button, provenance, input, mode, actions] = await Promise.all([details.boundingBox(), warning.boundingBox(), search.boundingBox(), toolbar.locator('.conversation-mode').boundingBox(), toolbar.locator('.conversation-toolbar-actions').boundingBox()]);
        return Boolean(button && provenance && input && mode && actions
          && provenance.y >= button.y + button.height - 1
          && (actions.x < button.x + button.width || Math.abs(mode.y - button.y) < 1)
          && input.width >= 96 && input.x >= 0 && input.x + input.width <= width + 1);
      }).toBe(true);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    }
  }
  await page.setViewportSize({ width: 412, height: 850 });
  await search.fill('Findable');
  await expect(page.getByText('Findable response', { exact: true })).toBeVisible();
  await expect(page.getByText('Start the example', { exact: true })).toHaveCount(0);
  await page.screenshot({ path: testInfo.outputPath('conversation-toolbar.png') });
});

test('session details: shared drawer copies native ID, fits phone and desktop, restores focus and closes on lock', async ({ page }, testInfo) => {
  await page.addInitScript(() => localStorage.setItem('herdr_default_agent_view', 'conversation'));
  await captureClipboard(page);
  await connectFedora(page, { capabilities: ['conversation_history', 'session_details'] });
  await setConversationFixture(page, {
    entries: [{ id: 'details-answer', timestamp: '', role: 'assistant', text: 'Synthetic details conversation' }],
    total: 1, capabilities: { source: 'recorded_history', active_branch: false },
  });
  await server(page, 0, {
    type: 'agents',
    agents: [{
      pane_id: 'w1:p1', status: 'working', project: 'Details workspace', agent: 'opencode',
      session_name: 'Details fixture', agent_session_id: 'ses_details_fixture',
      cwd: '/workspace/example/project', conversation_history_available: true,
    }],
  });
  await page.getByRole('button', { name: 'Open Details fixture on Fedora' }).click();
  await expect(page.getByText('Synthetic details conversation')).toBeVisible();
  await expect(page.getByText('Branch unverified', { exact: false })).toBeVisible();
  await setAutoCommands(page, false);

  const initialViewport = page.viewportSize()!;
  const drawer = page.getByRole('dialog', { name: 'Session details', exact: true });
  for (const view of ['Conversation', 'Terminal']) {
    if (view === 'Terminal') await page.getByRole('button', { name: 'Terminal view', exact: true }).click();
    const accessor = page.locator(view === 'Conversation' ? '.conversation-toolbar' : '.terminal-copy')
      .getByRole('button', { name: 'Session details', exact: true });
    if (view === 'Terminal') {
      const actions = page.locator('.terminal-copy');
      await expect(actions).toHaveCount(1);
      const copyOutput = actions.getByRole('button', { name: 'Copy', exact: true });
      await expect(copyOutput).toBeVisible();
      const detailsBox = (await accessor.boundingBox())!;
      const copyBox = (await copyOutput.boundingBox())!;
      expect(detailsBox.x + detailsBox.width).toBeLessThanOrEqual(copyBox.x);
      await setAutoCommands(page, true);
      await copyOutput.click();
      await expect.poll(() => copiedText(page)).toBe('Synthetic details conversation');
      await expect(drawer).toHaveCount(0);
      await setAutoCommands(page, false);
    }
    const before = (await commands(page)).filter(command => command.type === 'get_session_details').length;
    await accessor.click();
    await expect.poll(async () => (await commands(page)).filter(command => command.type === 'get_session_details').length).toBeGreaterThan(before);
    const request = await lastCommand(page, 'get_session_details');
    expect(request.target).toMatchObject({
      server_session_id: 'primary', pane_id: 'w1:p1', terminal_id: 'terminal-w1:p1',
      generation: 1, agent_session_id: 'ses_details_fixture',
    });
    await reply(page, request, {
      session_id: 'ses_details_fixture',
      title: 'Details fixture',
      cwd: `/workspace/example/${'long-directory-'.repeat(12)}/project`,
      todos_available: true,
      todos: [{ content: '<em>Review fixture</em>', status: 'in_progress', priority: 'high' }],
      subscriptions: {
        available: true, observed_at: 1_700_000_000_000,
        rows: [{
          label: '<b>Example plan</b>', provider: 'Example provider', status: 'available',
          detail: 'Usage < 25% & shared across sessions', weeklyReset: 'Friday',
          limits: 'Weekly: 75% remaining', paid: 'Paid plan', current: true,
        }],
      },
    });
    await expect(drawer).toHaveAttribute('id', 'session-details');
    await expect(drawer.getByRole('button', { name: 'Close', exact: true })).toBeFocused();
    const id = drawer.getByRole('textbox', { name: 'Native session ID', exact: true });
    await expect(id).toHaveValue('ses_details_fixture');
    await expect(id).toHaveAttribute('readonly', '');
    await expect(drawer.getByText('<em>Review fixture</em>', { exact: true })).toBeVisible();
    await expect(drawer.getByText('in progress / high', { exact: true })).toBeVisible();
    await expect(drawer.getByText('<b>Example plan</b>', { exact: true })).toBeVisible();
    await expect(drawer.getByText('Current', { exact: true })).toBeVisible();
    await expect(drawer.getByText('Usage < 25% & shared across sessions', { exact: true })).toBeVisible();
    await expect(drawer.getByText('Weekly: 75% remaining', { exact: true })).toBeVisible();
    await expect(drawer.getByText('Weekly reset: Friday', { exact: true })).toBeVisible();
    await expect(drawer.locator('time')).toHaveAttribute('datetime', '2023-11-14T22:13:20.000Z');
    await expect(drawer.getByText(/Usage is account-wide, not per session/)).toBeVisible();
    await expect(drawer.locator('em, b')).toHaveCount(0);
    const copy = drawer.getByRole('button', { name: 'Copy session ID', exact: true });
    await page.keyboard.press('Shift+Tab');
    await expect(copy).toBeFocused();
    await copy.click();
    await expect.poll(() => copiedText(page)).toBe('ses_details_fixture');
    await expect(drawer.getByRole('status').filter({ hasText: 'Session ID copied.' })).toBeVisible();

    for (const viewport of [initialViewport, { width: 1100, height: initialViewport.height }]) {
      await page.setViewportSize(viewport);
      await expect.poll(() => drawer.locator('.dialog-content').evaluate(element => {
        const box = element.getBoundingClientRect();
        return box.left >= 0 && box.top >= 0 && box.right <= innerWidth + 1 && box.bottom <= innerHeight + 1
          && element.scrollWidth <= element.clientWidth + 1
          && document.documentElement.scrollWidth <= document.documentElement.clientWidth;
      })).toBe(true);
      await page.screenshot({ path: testInfo.outputPath(`details-${view}-${viewport.width}.png`) });
      if (viewport.width === 1100) {
        const panel = (await drawer.locator('.dialog-content').boundingBox())!;
        expect(panel.x).toBeGreaterThan(0);
        expect(panel.x + panel.width).toBeCloseTo(1100, 0);
      }
    }
    await page.setViewportSize(initialViewport);
    if (view === 'Conversation') await drawer.getByRole('button', { name: 'Close', exact: true }).click();
    else await page.keyboard.press('Escape');
    await expect(drawer).toHaveCount(0);
    await expect(accessor).toBeFocused();
  }
  for (const request of (await commands(page)).filter(command => command.type === 'get_session_details')) {
    expect(request.target).toMatchObject({
      server_session_id: 'primary', pane_id: 'w1:p1', terminal_id: 'terminal-w1:p1',
      generation: 1, agent_session_id: 'ses_details_fixture',
    });
  }

  await page.locator('.terminal-copy').getByRole('button', { name: 'Session details', exact: true }).click();
  await expect(drawer).toBeVisible();
  await page.evaluate(() => {
    localStorage.setItem('herdr_require_device_unlock', 'true');
    localStorage.setItem('herdr_device_unlock_credential', 'AQ');
    document.dispatchEvent(new Event('freeze'));
  });
  await expect(page.getByRole('dialog', { name: 'Unlock Herdr', exact: true })).toBeVisible();
  await expect(drawer).toHaveCount(0);
  await expect(page.getByRole('textbox', { name: 'Native session ID', exact: true })).toHaveCount(0);
});

test('sessionless OpenCode: start view keeps composer capped through keyboard viewport contraction without a terminal lease', async ({ page }) => {
  await page.addInitScript(() => {
    localStorage.setItem('herdr_default_agent_view', 'conversation');
    localStorage.setItem('herdr_prompt_max_lines', '6');
    localStorage.setItem('herdr_terminal_resize_session', 'true');
    localStorage.setItem('herdr_terminal_height_lease', 'true');
  });
  await connectFedora(page, { capabilities: ['conversation_history', 'session_details', 'pane_size_opt_in', 'pane_realtime_delta'] });
  await server(page, 0, {
    type: 'agents',
    agents: [{
      pane_id: 'w1:p1', status: 'working', project: 'Start workspace', agent: 'opencode',
      agent_session_id: '', session_name: '', conversation_history_available: false,
    }],
  });
  await page.getByRole('button', { name: 'Open New session on Fedora' }).click();
  await expect(page.getByRole('heading', { name: 'New session', exact: true })).toBeVisible();
  await expect(page.getByText('No conversation started yet.', { exact: true })).toBeVisible();
  await expect(page.getByRole('log')).toHaveCount(0);
  await replyToPaneRead(page, 'Ready for the first prompt', false);
  const prompt = page.getByRole('combobox', { name: 'Prompt', exact: true });
  await expect(prompt).toBeEnabled();
  await prompt.fill(Array.from({ length: 30 }, (_, index) => `Synthetic line ${index}`).join('\n'));
  await page.evaluate(() => document.fonts.ready);
  const cap = await prompt.evaluate(element => {
    const style = getComputedStyle(element);
    return Math.min(6 * parseFloat(style.lineHeight) + parseFloat(style.paddingTop) + parseFloat(style.paddingBottom)
      + parseFloat(style.borderTopWidth) + parseFloat(style.borderBottomWidth), (window.visualViewport?.height ?? innerHeight) * .4);
  });
  await expect.poll(async () => (await prompt.boundingBox())!.height).toBeCloseTo(cap, 0);
  await expect.poll(() => prompt.evaluate(element => element.scrollHeight > element.clientHeight)).toBe(true);
  await prompt.press('End');
  await prompt.pressSequentially(' more text');
  await expect.poll(async () => (await prompt.boundingBox())!.height).toBeCloseTo(cap, 0);
  await expect(prompt).toBeFocused();

  // Model the keyboard's visual viewport without changing the layout viewport.
  await page.evaluate(() => {
    Object.defineProperty(window.visualViewport!, 'height', { configurable: true, value: 240 });
    window.visualViewport!.dispatchEvent(new Event('resize'));
  });
  await expect.poll(async () => (await prompt.boundingBox())!.height).toBeLessThanOrEqual(96);
  expect((await prompt.boundingBox())!.height).toBeLessThan(cap);
  await expect(prompt).toBeFocused();
  await prompt.pressSequentially(' still typing');
  await expect.poll(async () => (await prompt.boundingBox())!.height).toBeLessThanOrEqual(96);
  await page.evaluate(() => {
    Reflect.deleteProperty(window.visualViewport!, 'height');
    window.visualViewport!.dispatchEvent(new Event('resize'));
  });
  await expect.poll(async () => (await prompt.boundingBox())!.height).toBeCloseTo(cap, 0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
  expect((await commands(page)).filter(command => ['get_conversation_history', 'get_conversation_updates', 'watch_pane', 'lease_pane_size', 'release_pane_size'].includes(String(command.type)))).toHaveLength(0);
});
