// Sync on the project page (part 8 of
// https://github.com/nebari-dev/nebi/issues/740) against a real nebi-web
// and the e2e team server: the first push, a push, a pull of a version
// another machine pushed, versions that split (Keep mine and push, Use the
// server's), a tag moved on both sides, and a server project that was
// deleted or is no longer shared.
//
// One nebi-web is one machine, so "another machine" is a second copy of
// the server project imported here: it pushes through the client API as
// the same user. A second user (bob) acts on the team server's API with a
// dummy token, as the e2e team server takes.
import type { APIRequestContext, Page } from '@playwright/test';
import { expectNoCriticalOrSeriousA11yViolations } from '../e2e/helpers';
import { expect, type Nebi, test } from './fixtures';

const problems: string[] = [];
/** Console errors the test expects: the browser logs a refused request. */
const expected: RegExp[] = [];
test.beforeEach(({ page }) => {
  problems.length = 0;
  expected.length = 0;
  page.on('console', (message) => {
    if (message.type() !== 'error') return;
    if (expected.some((re) => re.test(message.text()))) return;
    problems.push(message.text());
  });
  page.on('pageerror', (error) => problems.push(error.message));
  page.on('response', (response) => {
    if (response.status() === 404) problems.push(`404 ${response.url()}`);
  });
});

const base64url = (value: string) => Buffer.from(value).toString('base64url');
const dummyToken = (user: string) =>
  `${base64url('{"alg":"none"}')}.${base64url(JSON.stringify({ user }))}.`;

type Response = Awaited<ReturnType<APIRequestContext['get']>>;
async function ok<T>(response: Response): Promise<T> {
  expect(response.ok(), await response.text()).toBe(true);
  const text = await response.text();
  return (text ? JSON.parse(text) : null) as T;
}

interface Version {
  id: string;
  description: string;
  sync_state?: string;
  tags?: string[];
}

/** The team server's API as a dummy user. */
async function teamServer(
  playwright: typeof import('@playwright/test'),
  nebi: Nebi,
  user: string,
) {
  return playwright.request.newContext({
    baseURL: `${nebi.state.teamServerUrl}/api/v1/`,
    extraHTTPHeaders: { Authorization: `Bearer ${dummyToken(user)}` },
  });
}

async function versionsOf(client: APIRequestContext, id: string) {
  return (
    await ok<{ versions: Version[] }>(await client.get(`projects/${id}/versions`))
  ).versions;
}

/** A new version on the latest, made through the client API. */
async function newVersion(
  client: APIRequestContext,
  nebi: Nebi,
  id: string,
  description: string,
) {
  const [latest] = await versionsOf(client, id);
  const made = await ok<{ version?: Version; job?: { id: string } }>(
    await client.post(`projects/${id}/versions`, {
      data: { from_version_id: latest?.id, description },
    }),
  );
  if (made.job?.id) await nebi.waitForJob(made.job.id);
  const [created] = await versionsOf(client, id);
  expect(created?.description).toBe(description);
  return created as Version;
}

async function pushViaApi(
  client: APIRequestContext,
  nebi: Nebi,
  id: string,
  data: object = {},
) {
  const { job } = await ok<{ job: { id: string } }>(
    await client.post(`projects/${id}/push`, { data }),
  );
  await nebi.waitForJob(job.id);
}

async function serverProjectId(client: APIRequestContext, id: string) {
  const { server_links } = await ok<{
    server_links: { active?: boolean; server_project_id: string }[];
  }>(await client.get(`projects/${id}/server-links`));
  return server_links.find((l) => l.active)?.server_project_id as string;
}

/** Imports another copy of a server project: "another machine". */
async function importCopy(
  client: APIRequestContext,
  nebi: Nebi,
  serverId: string,
  name: string,
) {
  const { project, job } = await ok<{
    project: { id: string };
    job: { id: string };
  }>(
    await client.post('projects/import-from-server', {
      data: { server_project_id: serverId, name },
    }),
  );
  await nebi.waitForJob(job.id);
  return project.id;
}

/** Leaves nebi-web as the other specs expect it: no projects, no server. */
async function cleanUp(client: APIRequestContext, nebi: Nebi) {
  const { projects } = await ok<{ projects: { id: string }[] }>(
    await client.get('projects'),
  );
  for (const project of projects) {
    const response = await client.delete(
      `projects/${project.id}?delete_files=true`,
    );
    if (response.status() === 202) {
      const { job } = (await response.json()) as { job: { id: string } };
      await nebi.waitForJob(job.id);
    }
  }
  const response = await client.delete('server');
  expect([204, 409]).toContain(response.status());
}

/**
 * Records every toast the page shows from now on (title and text) and the
 * most shown at once: the stand-in pixi ends jobs before a plain assertion
 * could read a running toast.
 */
async function recordToasts(page: Page) {
  await page.evaluate(() => {
    const w = window as unknown as {
      toastLog: { texts: string[]; most: number };
    };
    w.toastLog = { texts: [], most: 0 };
    const read = () => {
      const shown = Array.from(
        document.querySelectorAll('[data-slot="toast"]:not([hidden])'),
      );
      w.toastLog.most = Math.max(w.toastLog.most, shown.length);
      for (const item of shown) {
        const text = ['toast-title', 'toast-description']
          .map(
            (slot) =>
              item.querySelector(`[data-slot="${slot}"]`)?.textContent ?? '',
          )
          .join('');
        if (!w.toastLog.texts.includes(text)) w.toastLog.texts.push(text);
      }
    };
    new MutationObserver(read).observe(document.body, {
      subtree: true,
      childList: true,
      characterData: true,
    });
  });
}

async function recordedToasts(page: Page) {
  return page.evaluate(
    () =>
      (window as unknown as { toastLog: { texts: string[]; most: number } })
        .toastLog,
  );
}

const toolbar = (page: Page) =>
  page.getByRole('toolbar', { name: 'Version actions' });
const toast = (page: Page, text: string) =>
  page.getByText(text, { exact: true }).first();

test('push, pull, versions that split, and tags that differ', async ({
  page,
  nebi,
  playwright,
}) => {
  test.setTimeout(240_000);
  const client = await nebi.api();
  await cleanUp(client, nebi);
  try {
    await nebi.connectToTeamServer('e2e.sync.alice');
    await nebi.signIn(page);
    const { project, job } = await nebi.createProject('e2e-sync');
    await nebi.waitForJob(job.id);

    // The first push asks for the name on the server.
    await page.goto(`/projects/${project.id}`);
    await toolbar(page).getByRole('button', { name: 'Push to server' }).click();
    const first = page.getByRole('dialog', {
      name: 'Create this project on the server?',
    });
    await expect(first.getByLabel('Name on the server')).toHaveValue('e2e-sync');
    await expect(first).toContainText('You’ll be the owner.');
    await first.getByLabel('Name on the server').fill('e2e-sync-server');
    await first.getByRole('button', { name: 'Create and push' }).click();
    await expect(first).toBeHidden();
    await expect(toast(page, 'Project created on the server')).toBeVisible({
      timeout: 30_000,
    });
    await expect(toast(page, 'e2e-sync-server · 1 version')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Pull' })).toBeEnabled();
    await expect(
      toolbar(page).getByRole('button', { name: 'Push to server' }),
    ).toHaveCount(0);

    // A second version, pushed from its page.
    const second = await newVersion(client, nebi, project.id, 'Second version');
    await page.goto(`/projects/${project.id}/versions/${second.id}`);
    const rail = page.getByRole('navigation', { name: 'Version history' });
    await expect(rail.getByRole('link').first()).toContainText('Not pushed');
    await toolbar(page).getByRole('button', { name: 'Push to server' }).click();
    await expect(toast(page, 'Version pushed')).toBeVisible({ timeout: 30_000 });
    await expect(rail.getByRole('link').first()).not.toContainText(
      'Not pushed',
    );

    // Another machine pushes: this one is behind, and Pull brings it.
    const serverId = await serverProjectId(client, project.id);
    const other = await importCopy(client, nebi, serverId, 'e2e-sync-other');
    await newVersion(client, nebi, other, 'Third version, from elsewhere');
    await pushViaApi(client, nebi, other);
    await page.goto(`/projects/${project.id}`);
    await page.getByRole('button', { name: 'Pull' }).click();
    // The background pull may have brought it first.
    await expect(
      toast(page, 'New version pulled').or(
        toast(page, 'No new versions on the server'),
      ),
    ).toBeVisible({ timeout: 30_000 });
    await expect(rail.getByRole('link').first()).toContainText(
      'Third version, from elsewhere',
    );

    // Both sides make a version: they split.
    const mine = await newVersion(client, nebi, project.id, 'Mine, not pushed');
    await newVersion(client, nebi, other, 'Theirs, pushed first');
    await pushViaApi(client, nebi, other);
    await page.goto(`/projects/${project.id}/versions/${mine.id}`);
    const banner = page
      .getByRole('alert')
      .filter({ hasText: 'New versions on the server' });
    await expect(banner).toBeVisible({ timeout: 15_000 });
    await expect(page.getByRole('button', { name: 'Pull' })).toBeDisabled();

    // Push to server is refused for the new version: Keep mine and push.
    await toolbar(page).getByRole('button', { name: 'Push to server' }).click();
    const split = page.getByRole('dialog', {
      name: 'New versions on the server',
    });
    await expect(split).toContainText('Theirs, pushed first');
    await split.getByRole('button', { name: 'Keep mine and push' }).click();
    await expect(toast(page, 'Your version is the latest')).toBeVisible({
      timeout: 30_000,
    });
    await expect(banner).toHaveCount(0, { timeout: 30_000 });
    await expect(page).not.toHaveURL(new RegExp(mine.id));
    await expect(page.getByRole('button', { name: 'Pull' })).toBeEnabled({
      timeout: 15_000,
    });
    const afterRebase = await versionsOf(client, project.id);
    expect(afterRebase[0]?.description).toBe('Mine, not pushed');
    expect(afterRebase[0]?.sync_state).toBe('on_server');

    // Split again, with my unpushed version installed; Choose, then Use the
    // server's: the uninstall is a step of it, in its one toast (x41).
    const pullOther = await ok<{ job: { id: string } }>(
      await client.post(`projects/${other}/pull`, { data: {} }),
    );
    await nebi.waitForJob(pullOther.job.id);
    const mineAgain = await newVersion(client, nebi, project.id, 'Mine again');
    const installMine = await ok<{ job: { id: string } }>(
      await client.post(`projects/${project.id}/install`, {
        data: { version_id: mineAgain.id },
      }),
    );
    await nebi.waitForJob(installMine.job.id);
    await newVersion(client, nebi, other, 'Theirs again');
    await pushViaApi(client, nebi, other);
    await page.goto(`/projects/${project.id}`);
    await expect(banner).toBeVisible({ timeout: 15_000 });
    await banner.getByRole('button', { name: 'Choose' }).click();
    await split.getByRole('radio', { name: 'Use the server’s' }).click();
    await recordToasts(page);
    await split
      .getByRole('button', { name: 'Delete mine and use the server’s' })
      .click();
    await expect(toast(page, 'Version deleted')).toBeVisible({
      timeout: 30_000,
    });
    await expect(toast(page, 'Nothing is installed for this project.')).toBeVisible();
    const seen = await recordedToasts(page);
    // The running toast had the prototype's warning before the fact; the
    // uninstall said nothing of its own; one toast all along.
    expect(seen.texts).toContain(
      'Deleting your version…The installed version is uninstalled first.',
    );
    expect(seen.texts.filter((t) => t.includes('Version uninstalled'))).toEqual(
      [],
    );
    expect(seen.most).toBe(1);
    await expect(banner).toHaveCount(0, { timeout: 15_000 });
    const afterReset = await versionsOf(client, project.id);
    expect(afterReset.map((v) => v.description)).not.toContain('Mine again');
    await expect(rail.getByRole('link').first()).toContainText(
      'Theirs again',
      { timeout: 15_000 },
    );

    // A tag moved on both sides: the tags banner, then Use the server's.
    const [latest, previous] = await versionsOf(client, project.id);
    await ok(
      await client.put(`projects/${project.id}/tags/stable`, {
        data: { version_id: previous?.id },
      }),
    );
    await pushViaApi(client, nebi, project.id);
    const pullTag = await ok<{ job: { id: string } }>(
      await client.post(`projects/${other}/pull`, { data: {} }),
    );
    await nebi.waitForJob(pullTag.job.id);
    await ok(
      await client.put(`projects/${other}/tags/stable`, {
        data: { version_id: latest?.id, move: true },
      }),
    );
    await pushViaApi(client, nebi, other);
    const [, , third] = await versionsOf(client, project.id);
    await ok(
      await client.put(`projects/${project.id}/tags/stable`, {
        data: { version_id: third?.id, move: true },
      }),
    );
    await page.goto(`/projects/${project.id}`);
    const tagsBanner = page
      .getByRole('alert')
      .filter({ hasText: 'Tags differ from the server' });
    await expect(tagsBanner).toBeVisible({ timeout: 15_000 });
    await tagsBanner.getByRole('button', { name: 'Choose' }).click();
    const tags = page.getByRole('dialog', {
      name: 'Tags differ from the server',
    });
    await expect(tags.getByRole('radio', { name: 'Use the server’s' })).toBeChecked();
    await tags.getByRole('button', { name: 'Use the server’s tags' }).click();
    await expect(toast(page, 'Tag updated from the server')).toBeVisible({
      timeout: 30_000,
    });
    await expect(tagsBanner).toHaveCount(0, { timeout: 15_000 });
    const tagged = await versionsOf(client, project.id);
    expect(tagged.find((v) => v.id === latest?.id)?.tags).toContain('stable');

    // Unlink from server: Pull leaves the header.
    await page.getByRole('button', { name: 'Unlink from server' }).click();
    const unlink = page.getByRole('dialog', {
      name: 'Unlink e2e-sync from the server?',
    });
    await unlink.getByRole('button', { name: 'Unlink' }).click();
    await expect(unlink).toBeHidden();
    await expect(page.getByRole('button', { name: 'Pull' })).toHaveCount(0);
    expect(problems).toEqual([]);
  } finally {
    await cleanUp(client, nebi);
  }
});

test('a server project that was deleted, and one no longer shared', async ({
  page,
  nebi,
  playwright,
}) => {
  test.setTimeout(180_000);
  const client = await nebi.api();
  await cleanUp(client, nebi);
  const alice = await teamServer(playwright, nebi, 'e2e.sync.alice');
  const bob = await teamServer(playwright, nebi, 'e2e.sync.bob');
  try {
    await nebi.connectToTeamServer('e2e.sync.alice');
    const aliceId = (await ok<{ id: string }>(await alice.get('auth/me'))).id;
    const bobId = (await ok<{ id: string }>(await bob.get('auth/me'))).id;
    await nebi.signIn(page);

    const made: Record<string, string> = {};
    for (const name of ['e2e-sync-gone', 'e2e-sync-denied']) {
      const { project, job } = await nebi.createProject(name);
      await nebi.waitForJob(job.id);
      await pushViaApi(client, nebi, project.id, { server_name: name });
      made[name] = project.id;
    }
    const gone = made['e2e-sync-gone'] as string;
    const denied = made['e2e-sync-denied'] as string;

    // Deleted on the server by its owner.
    await ok(await alice.delete(`projects/${await serverProjectId(client, gone)}`));
    // Bob becomes an owner of the other, then takes alice off it.
    const deniedServerId = await serverProjectId(client, denied);
    await ok(
      await client.put(`projects/${denied}/access/user/${bobId}`, {
        data: { role: 'owner' },
      }),
    );
    await ok(
      await bob.delete(`projects/${deniedServerId}/access/user/${aliceId}`),
    );

    // The refresh on open is refused for both: the browser logs it.
    expected.push(/status of 409/);
    for (const [id, title, text] of [
      [
        gone,
        'Deleted on the server',
        'e2e-sync-gone was deleted on the server. Versions on this machine are kept.',
      ],
      [
        denied,
        'Access removed',
        'You no longer have access to e2e-sync-denied on the server. Versions on this machine are kept.',
      ],
    ] as const) {
      await page.goto(`/projects/${id}`);
      const banner = page.getByRole('alert').filter({ hasText: title });
      await expect(banner).toContainText(text, { timeout: 15_000 });
      await expect(page.getByRole('button', { name: 'Pull' })).toBeDisabled();
      await banner.getByRole('button', { name: 'Details' }).click();
      const details = page.getByRole('dialog', { name: 'Server link' });
      await expect(details).toContainText(
        title === 'Deleted on the server'
          ? 'Deleted on the server since'
          : 'Access removed since',
      );
      await page.keyboard.press('Escape');
      await expect(details).toBeHidden();
    }

    // The projects list says it too.
    await page.goto('/projects');
    await expect(page.getByText('Needs attention')).toHaveCount(2, {
      timeout: 15_000,
    });
    expect(problems).toEqual([]);
  } finally {
    await alice.dispose();
    await bob.dispose();
    await cleanUp(client, nebi);
  }
});

test('a first push whose name is taken on the server says so at the field only (c44, c43)', async ({
  page,
  nebi,
  playwright,
}) => {
  test.setTimeout(180_000);
  const client = await nebi.api();
  await cleanUp(client, nebi);
  const alice = await teamServer(playwright, nebi, 'e2e.sync.alice');
  const bob = await teamServer(playwright, nebi, 'e2e.sync.bob');
  try {
    await nebi.connectToTeamServer('e2e.sync.alice');
    const aliceId = (await ok<{ id: string }>(await alice.get('auth/me'))).id;
    const bobId = (await ok<{ id: string }>(await bob.get('auth/me'))).id;
    await nebi.signIn(page);

    // A server project alice cannot see takes the name: she pushes it, bob
    // becomes its owner and takes her off it.
    const { project: taker, job: takerJob } =
      await nebi.createProject('e2e-sync-taker');
    await nebi.waitForJob(takerJob.id);
    await pushViaApi(client, nebi, taker.id, { server_name: 'e2e-sync-taken' });
    const takenId = await serverProjectId(client, taker.id);
    await ok(
      await client.put(`projects/${taker.id}/access/user/${bobId}`, {
        data: { role: 'owner' },
      }),
    );
    await ok(await bob.delete(`projects/${takenId}/access/user/${aliceId}`));
    await ok(await client.post('server/projects/refresh'));

    const { project, job } = await nebi.createProject('e2e-sync-first');
    await nebi.waitForJob(job.id);
    await page.goto(`/projects/${project.id}`);
    await recordToasts(page);
    await toolbar(page).getByRole('button', { name: 'Push to server' }).click();
    const first = page.getByRole('dialog', {
      name: 'Create this project on the server?',
    });
    const name = first.getByLabel('Name on the server');
    await name.fill('e2e-sync-taken');
    await first.getByRole('button', { name: 'Create and push' }).click();
    // The push job is refused: the dialog asks again, the error at the field.
    await expect(
      first.getByText('This name is already taken on the server.'),
    ).toBeVisible({ timeout: 30_000 });
    await expect(name).toHaveValue('e2e-sync-taken');
    await expect(
      first.getByRole('button', { name: 'Create and push' }),
    ).toBeDisabled();

    // Another name: created, and no "Couldn't push" toast was ever shown.
    await name.fill('e2e-sync-taken-2');
    await first.getByRole('button', { name: 'Create and push' }).click();
    await expect(first).toBeHidden();
    await expect(toast(page, 'Project created on the server')).toBeVisible({
      timeout: 30_000,
    });
    const seen = await recordedToasts(page);
    expect(seen.texts.filter((t) => t.includes('Couldn’t push'))).toEqual([]);
    expect(
      seen.texts.filter((t) =>
        t.includes('A project with that name already exists on the server.'),
      ),
    ).toEqual([]);
    expect(problems).toEqual([]);
  } finally {
    await alice.dispose();
    await bob.dispose();
    await cleanUp(client, nebi);
  }
});

test('the sync dialogs and banners pass axe in light and dark @a11y', async ({
  page,
  nebi,
}) => {
  test.setTimeout(180_000);
  const client = await nebi.api();
  await cleanUp(client, nebi);
  try {
    await nebi.connectToTeamServer('e2e.sync.alice');
    await nebi.signIn(page);
    const { project, job } = await nebi.createProject('e2e-sync-a11y');
    await nebi.waitForJob(job.id);
    await pushViaApi(client, nebi, project.id, { server_name: 'e2e-sync-a11y' });
    const serverId = await serverProjectId(client, project.id);
    const other = await importCopy(client, nebi, serverId, 'e2e-sync-a11y-2');
    await newVersion(client, nebi, project.id, 'Mine');
    await newVersion(client, nebi, other, 'Theirs');
    await pushViaApi(client, nebi, other);
    const { project: fresh, job: freshJob } =
      await nebi.createProject('e2e-sync-a11y-new');
    await nebi.waitForJob(freshJob.id);

    for (const theme of ['light', 'dark'] as const) {
      await page.emulateMedia({ colorScheme: theme });
      // The split banner and its dialog.
      await page.goto(`/projects/${project.id}`);
      const banner = page
        .getByRole('alert')
        .filter({ hasText: 'New versions on the server' });
      await expect(banner).toBeVisible({ timeout: 15_000 });
      await expectNoCriticalOrSeriousA11yViolations(page);
      await banner.getByRole('button', { name: 'Choose' }).click();
      const split = page.getByRole('dialog', {
        name: 'New versions on the server',
      });
      await expect(split).toBeVisible();
      await expectNoCriticalOrSeriousA11yViolations(page);
      await page.keyboard.press('Escape');
      await expect(split).toBeHidden();
      // The first-push dialog.
      await page.goto(`/projects/${fresh.id}`);
      await toolbar(page)
        .getByRole('button', { name: 'Push to server' })
        .click();
      const first = page.getByRole('dialog', {
        name: 'Create this project on the server?',
      });
      await expect(first).toBeVisible();
      await expectNoCriticalOrSeriousA11yViolations(page);
      await page.keyboard.press('Escape');
    }
    expect(problems).toEqual([]);
  } finally {
    await cleanUp(client, nebi);
  }
});
