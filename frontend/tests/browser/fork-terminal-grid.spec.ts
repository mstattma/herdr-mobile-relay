import { expect, test } from '@playwright/test';
import { saveDeviceCredential } from '../support/journey-device';
import { commands, connectFedora, handshake, server, setAutoCommands } from '../support/journey-relay';

for (const reader of [false, true]) {
  test(`OpenCode strict grid synthetic screenshot (reader=${reader})`, async ({ page }, testInfo) => {
    await page.addInitScript(() => {
      localStorage.setItem('herdr_default_agent_view', 'terminal');
      localStorage.setItem('herdr_terminal_resize_session', 'true');
      localStorage.setItem('herdr_terminal_height_lease', 'true');
    });
    const capabilities = ['attention_classification', 'pane_size_opt_in', 'pane_size_opt_in_rows', 'slash_commands'];
    await connectFedora(page, { capabilities });
    if (reader) {
      await saveDeviceCredential(page, { id: 'credential-reader', deviceId: 'device-reader', secret: 'R'.repeat(43), role: 'reader' });
      await handshake(page, 0, { capabilities });
    }
    await server(page, 0, {
      type: 'agents',
      agents: [{ pane_id: 'w1:p1', status: 'working', project: 'Synthetic grid', agent: 'opencode', agent_session_id: 'ses_grid_fixture' }],
    });
    await setAutoCommands(page, false);
    await page.getByRole('button', { name: 'Open Synthetic grid on Fedora' }).click();
    // Entirely synthetic physical rows, including a double-width emoji before the sidebar.
    const rows = [
      'Synthetic main'.padEnd(60) + 'Synthetic sidebar'.padEnd(30),
      'Main content'.padEnd(60) + '\u2502 Sidebar A'.padEnd(30),
      `\u{1f680}${' '.repeat(58)}` + '\u2502 Sidebar B'.padEnd(30),
      '', '', '', ' '.repeat(90),
      '\u2500'.repeat(90), '\u2500'.repeat(4),
      'Synthetic footer once'.padEnd(90),
    ];
    const sendGrid = async () => server(page, 0, {
      type: 'pane_content', pane_id: 'w1:p1', format: 'ansi', content: rows.join('\n'),
    });
    await sendGrid();
    const terminal = page.getByRole('log');
    const lines = terminal.locator('.ansi-line');
    await expect(lines).toHaveCount(rows.length);
    await expect(terminal).toHaveClass(/strict-grid/);
    await expect(terminal).not.toHaveClass(/resize-(layout|pending)/);
    expect(await lines.allTextContents()).toEqual(rows);
    const geometry = await terminal.evaluate((element) => {
      const physical = [...element.querySelectorAll<HTMLElement>('.ansi-line')];
      const cellWidth = Number.parseFloat(element.style.getPropertyValue('--terminal-cell-width'));
      return {
        cellWidth,
        lineHeight: Number.parseFloat(getComputedStyle(element).lineHeight),
        heights: physical.map((row) => row.getBoundingClientRect().height),
        sidebarColumns: physical.slice(1, 3).map((row) => (
          row.querySelector('.terminal-cell-box')!.getBoundingClientRect().left - row.getBoundingClientRect().left
        ) / cellWidth),
        rowScrollers: physical.filter((row) => getComputedStyle(row).overflowX === 'auto').length,
        scrolls: element.scrollWidth > element.clientWidth,
      };
    });
    expect(geometry.cellWidth).toBeGreaterThan(0);
    for (const height of geometry.heights) expect(Math.abs(height - geometry.lineHeight)).toBeLessThan(0.1);
    for (const column of geometry.sidebarColumns) expect(Math.abs(column - 60)).toBeLessThan(0.1);
    expect(geometry.rowScrollers).toBe(0);
    expect(geometry.scrolls).toBe(true);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
    await testInfo.attach('synthetic-opencode-grid-left', { body: await terminal.screenshot(), contentType: 'image/png' });
    await terminal.evaluate((element) => { element.scrollLeft = element.scrollWidth - element.clientWidth; });
    const offset = await terminal.evaluate((element) => element.scrollLeft);
    expect(offset).toBeGreaterThan(0);
    rows[1] = rows[1].replace('Main content', 'Next content');
    await sendGrid();
    await expect(lines.nth(1)).toContainText('Next content');
    expect(await lines.allTextContents()).toEqual(rows);
    await expect(terminal.getByText('Synthetic footer once', { exact: true })).toHaveCount(1);
    expect(await terminal.evaluate((element) => element.scrollLeft)).toBeCloseTo(offset, 0);
    await testInfo.attach('synthetic-opencode-grid-sidebar', { body: await terminal.screenshot(), contentType: 'image/png' });
    expect((await commands(page)).filter(command => ['lease_pane_size', 'release_pane_size'].includes(String(command.type)))).toHaveLength(0);
    if (reader) await expect(page.getByRole('status').filter({ hasText: 'Reader access is read only' })).toBeVisible();
  });
}
