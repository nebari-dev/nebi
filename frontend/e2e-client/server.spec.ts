// The Server page against a real nebi-web and the e2e team server (see
// fixtures.ts and global-setup.ts). The team server is a dummy server, so
// the dialog offers it the token field alone, and the test connects with
// an unsigned token, as the dummy server takes. The browser (device)
// sign-in needs an identity provider, which the e2e setup has none of: it
// is covered by the component tests (src/pages/server/ConnectDialog.test.tsx).
import type { APIRequestContext, Page } from '@playwright/test';
import { expectNoCriticalOrSeriousA11yViolations } from '../e2e/helpers';
import { expect, type Nebi, test } from './fixtures';

const problems: string[] = [];
test.beforeEach(({ page }) => {
  problems.length = 0;
  page.on('console', (message) => {
    if (message.type() === 'error') problems.push(message.text());
  });
  page.on('pageerror', (error) => problems.push(error.message));
  page.on('response', (response) => {
    if (response.status() === 404) problems.push(`404 ${response.url()}`);
  });
});

/** An unsigned token for the dummy team server. */
const base64url = (value: string) =>
  Buffer.from(value).toString('base64url');
const dummyToken = (user: string) =>
  `${base64url('{"alg":"none"}')}.${base64url(JSON.stringify({ user }))}.`;

async function storedByThePage(page: Page): Promise<string> {
  return page.evaluate(() =>
    JSON.stringify([{ ...localStorage }, { ...sessionStorage }, document.cookie]),
  );
}

async function ok<T>(
  response: Awaited<ReturnType<APIRequestContext['get']>>,
): Promise<T> {
  expect(response.ok(), await response.text()).toBe(true);
  return (await response.json()) as T;
}

/** Deletes a project and its folder, and waits for the job. */
async function deleteProject(
  client: APIRequestContext,
  nebi: Nebi,
  id: string,
) {
  const { job } = await ok<{ job: { id: string } }>(
    await client.delete(`projects/${id}?delete_files=true`),
  );
  await nebi.waitForJob(job.id);
}

/** Leaves nebi-web as the other specs expect it: no projects, no server. */
async function cleanUp(client: APIRequestContext, nebi: Nebi) {
  const { projects } = await ok<{ projects: { id: string }[] }>(
    await client.get('projects'),
  );
  for (const project of projects) {
    await deleteProject(client, nebi, project.id);
  }
  const response = await client.delete('server');
  expect([204, 409]).toContain(response.status());
}

test('connect with a token, list, refresh, open, import, search and disconnect', async ({
  page,
  nebi,
}) => {
  const client = await nebi.api();
  await cleanUp(client, nebi);
  const host = new URL(nebi.state.teamServerUrl).host;
  const token = dummyToken('e2e.owner');

  try {
    await nebi.signIn(page);
    await page.getByRole('banner').getByRole('link', { name: 'Server' }).click();
    await expect(
      page.getByRole('heading', { level: 1, name: 'Server' }),
    ).toBeVisible();
    await expect(
      page.getByRole('heading', { name: 'No server connected' }),
    ).toBeVisible();

    // Connect: the address, then the token field alone (a dummy server).
    await page.getByRole('button', { name: 'Connect server' }).click();
    const connect = page.getByRole('dialog', { name: 'Connect server' });
    await connect
      .getByLabel('Server URL')
      .fill(nebi.state.teamServerUrl);
    await connect.getByRole('button', { name: 'Connect' }).click();
    const signIn = page.getByRole('dialog', { name: `Sign in to ${host}` });
    await expect(signIn).toBeVisible();
    await expect(signIn.getByRole('tab')).toHaveCount(0);
    await signIn.getByLabel('API token', { exact: true }).fill(token);
    await signIn.getByRole('button', { name: 'Sign in' }).click();
    await expect(signIn).toBeHidden();
    const facts = page.locator('main dl').first();
    await expect(facts).toContainText(host);
    await expect(facts).toContainText('e2e.owner');
    await expect(
      page.getByRole('banner').getByRole('link', {
        name: `Connected to ${host}. Open the Server page`,
      }),
    ).toBeVisible();
    await expect(
      page.getByText('Nothing is shared with you on this server yet.'),
    ).toBeVisible();

    // Two projects pushed to the server; one is then removed from here.
    const pushed: Record<string, string> = {};
    for (const name of ['e2e-srv-alpha', 'e2e-srv-beta']) {
      const { project, job } = await nebi.createProject(name);
      await nebi.waitForJob(job.id);
      const push = await ok<{ job: { id: string } }>(
        await client.post(`projects/${project.id}/push`, {
          data: { server_name: name },
        }),
      );
      await nebi.waitForJob(push.job.id);
      pushed[name] = project.id;
    }
    await deleteProject(client, nebi, pushed['e2e-srv-beta'] as string);

    // Refresh reads the server's list.
    await page
      .getByRole('button', { name: 'Refresh the server’s project list' })
      .click();
    const alpha = page.getByRole('row').filter({ hasText: 'e2e-srv-alpha' });
    const beta = page.getByRole('row').filter({ hasText: 'e2e-srv-beta' });
    await expect(alpha).toContainText('On this machine (1)');
    await expect(alpha).toContainText('Owner');
    await expect(alpha).toContainText('e2e.owner (you)');
    await expect(beta).not.toContainText('On this machine');
    await expect(
      beta.getByRole('button', { name: 'Import and install' }),
    ).toBeVisible();

    // Search, with the API.
    const search = page.getByRole('searchbox', {
      name: 'Search server projects',
    });
    await search.fill('beta');
    await expect(alpha).toHaveCount(0);
    await expect(beta).toBeVisible();
    await search.fill('');
    await expect(alpha).toBeVisible();

    // Open project goes to the copy on this machine.
    await alpha.getByRole('link', { name: 'Open project' }).click();
    await expect(page).toHaveURL(
      new RegExp(`/projects/${pushed['e2e-srv-alpha']}$`),
    );
    await page.goBack();

    // Import another copy, with the name offered.
    await page
      .getByRole('button', { name: 'More actions for e2e-srv-alpha' })
      .click();
    await page.getByRole('menuitem', { name: 'Import another copy' }).click();
    const copy = page.getByRole('dialog', {
      name: 'Import another copy of this project?',
    });
    await expect(copy.getByLabel('Project name')).toHaveValue(
      'e2e-srv-alpha-2',
    );
    await copy.getByRole('button', { name: 'Import' }).click();
    await expect(copy).toBeHidden();
    await expect(page.getByText('e2e-srv-alpha-2 imported')).toBeVisible({
      timeout: 30_000,
    });
    await expect(alpha).toContainText('On this machine (2)', {
      timeout: 10_000,
    });

    // Import and install the project that is not here any more.
    await beta.getByRole('button', { name: 'Import and install' }).click();
    const install = page.getByRole('dialog', {
      name: 'Import and install this project?',
    });
    await expect(install.getByLabel('Project name')).toHaveValue(
      'e2e-srv-beta',
    );
    // The row's actions as they change: the stand-in pixi finishes too fast
    // to catch "Importing…" with a plain assertion, so every text the row
    // shows is recorded.
    await page.evaluate(() => {
      const w = window as unknown as { rowTexts: string[] };
      w.rowTexts = [];
      const read = () => {
        const group = document.querySelector(
          '[aria-label="Actions for e2e-srv-beta"]',
        );
        const text = group?.textContent?.trim() ?? '';
        if (text && w.rowTexts.at(-1) !== text) w.rowTexts.push(text);
      };
      read();
      new MutationObserver(read).observe(document.body, {
        subtree: true,
        childList: true,
        characterData: true,
      });
    });
    await install.getByRole('button', { name: 'Import and install' }).click();
    await expect(install).toBeHidden();
    await expect(
      page.getByText('e2e-srv-beta imported and installed'),
    ).toBeVisible({ timeout: 30_000 });
    await expect(beta.getByRole('link', { name: 'Open project' })).toBeVisible(
      { timeout: 10_000 },
    );
    // While it ran the row said so (c28), and never offered a second
    // "Import and install".
    const rowTexts = await page.evaluate(
      () => (window as unknown as { rowTexts: string[] }).rowTexts,
    );
    expect(rowTexts[0]).toBe('Import and install');
    expect(rowTexts.at(-1)).toBe('Open project');
    expect(rowTexts.some((text) => text.includes('Importing…'))).toBe(true);
    expect(
      rowTexts.slice(1).filter((text) => text.includes('Import and install')),
    ).toEqual([]);

    // The token the user pasted is kept nowhere the page can write.
    const stored = await storedByThePage(page);
    expect(stored).not.toContain(token);
    expect(stored).not.toContain('eyJ');

    // Disconnect: the projects stay.
    await page.getByRole('button', { name: 'Disconnect' }).click();
    const disconnect = page.getByRole('dialog', {
      name: `Disconnect from ${host}?`,
    });
    await expect(disconnect).toContainText(
      'Imported projects stay on this machine and keep working.',
    );
    await disconnect.getByRole('button', { name: 'Disconnect' }).click();
    await expect(page.getByText(`Disconnected from ${host}`)).toBeVisible();
    await expect(
      page.getByRole('heading', { name: 'No server connected' }),
    ).toBeVisible();
    const { projects } = await ok<{ projects: { name: string }[] }>(
      await client.get('projects'),
    );
    expect(projects.map((p) => p.name).sort()).toEqual([
      'e2e-srv-alpha',
      'e2e-srv-alpha-2',
      'e2e-srv-beta',
    ]);
    expect(problems).toEqual([]);
  } finally {
    await cleanUp(client, nebi);
  }
});

test('the Server page passes axe in light and dark @a11y', async ({
  page,
  nebi,
}) => {
  const client = await nebi.api();
  await cleanUp(client, nebi);
  try {
    await nebi.signIn(page);
    // Not connected.
    for (const theme of ['light', 'dark'] as const) {
      await page.emulateMedia({ colorScheme: theme });
      await page.goto('/server');
      await expect(
        page.getByRole('heading', { name: 'No server connected' }),
      ).toBeVisible();
      await expectNoCriticalOrSeriousA11yViolations(page);
    }
    // Connected, with a project on the server and its copy here.
    await nebi.connectToTeamServer('e2e.viewer');
    const { project, job } = await nebi.createProject('e2e-srv-axe');
    await nebi.waitForJob(job.id);
    const push = await ok<{ job: { id: string } }>(
      await client.post(`projects/${project.id}/push`, {
        data: { server_name: 'e2e-srv-axe' },
      }),
    );
    await nebi.waitForJob(push.job.id);
    await ok(await client.post('server/projects/refresh'));
    for (const theme of ['light', 'dark'] as const) {
      await page.emulateMedia({ colorScheme: theme });
      await page.goto('/server');
      await expect(
        page.getByRole('row').filter({ hasText: 'e2e-srv-axe' }),
      ).toBeVisible();
      await expectNoCriticalOrSeriousA11yViolations(page);
      // The connect dialog, and the import dialog.
      await page
        .getByRole('button', { name: 'More actions for e2e-srv-axe' })
        .click();
      await page
        .getByRole('menuitem', { name: 'Import another copy' })
        .click();
      await expect(
        page.getByRole('dialog', {
          name: 'Import another copy of this project?',
        }),
      ).toBeVisible();
      await expectNoCriticalOrSeriousA11yViolations(page);
      await page.keyboard.press('Escape');
    }
    expect(problems).toEqual([]);
  } finally {
    await cleanUp(client, nebi);
  }
});
