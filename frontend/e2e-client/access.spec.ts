// Manage access (part 7 of https://github.com/nebari-dev/nebi/issues/742)
// against a real nebi-web and the e2e team server, a dummy server: an
// owner shares a pushed project with a user and a group, changes and
// removes access, is refused lowering the last owner, and opens the same
// dialog from the Server page; a Can view user sees the read-only form and
// removes their own access. The projects are pushed through the client API
// (the Push button is another part's). A second user and a group exist on
// the server once a request carries their dummy token.
import {
  type APIRequestContext,
  type Page,
  request,
} from '@playwright/test';
import {
  expectNoCriticalOrSeriousA11yViolations,
  expectResolvedTheme,
} from '../e2e/helpers';
import { expect, type Nebi, test } from './fixtures';

const OWNER = 'e2e-acc-owner';
const PAT = 'e2e-acc-pat';
const TEAM = 'e2e-acc-team';

// The words the error map (src/lib/errors.ts) gives these refusals.
const LAST_OWNER = 'A project needs an owner. Make someone else an owner first.';
const DENIED = 'You don’t have access to this project on the server.';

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
// The refusals these tests cause on purpose (last_owner, and forbidden or
// server_denied once access is removed) are 409s the browser logs.
const unexpected = () =>
  problems.filter((p) => !/the server responded with a status of 409/.test(p));

const base64url = (value: string) => Buffer.from(value).toString('base64url');
const dummyToken = (user: string, groups: string[] = []) =>
  `${base64url('{"alg":"none"}')}.${base64url(JSON.stringify({ user, groups }))}.`;

const contexts: APIRequestContext[] = [];
/** The team server's API as a dummy user, as another machine would call it. */
async function teamServer(nebi: Nebi, user: string, groups: string[] = []) {
  const context = await request.newContext({
    baseURL: `${nebi.state.teamServerUrl}/api/v1/`,
    extraHTTPHeaders: { Authorization: `Bearer ${dummyToken(user, groups)}` },
  });
  contexts.push(context);
  return context;
}

async function ok<T>(
  response: Awaited<ReturnType<APIRequestContext['get']>>,
): Promise<T> {
  expect(response.ok(), await response.text()).toBe(true);
  return (await response.json()) as T;
}

/** Leaves nebi-web as the other specs expect it: no projects, no server. */
async function cleanUp(nebi: Nebi) {
  const client = await nebi.api();
  const { projects } = await ok<{ projects: { id: string }[] }>(
    await client.get('projects'),
  );
  for (const project of projects) {
    const { job } = await ok<{ job: { id: string } }>(
      await client.delete(`projects/${project.id}?delete_files=true`),
    );
    await nebi.waitForJob(job.id);
  }
  const response = await client.delete('server');
  expect([204, 409]).toContain(response.status());
}

test.afterEach(async ({ nebi }) => {
  await cleanUp(nebi);
  for (const context of contexts.splice(0)) await context.dispose();
});

/** Makes pat and the team known to the server: their first request. */
async function registerTeammates(nebi: Nebi) {
  const pat = await teamServer(nebi, PAT, [TEAM]);
  const me = await ok<{ id: string }>(await pat.get('auth/me'));
  return { pat, patId: me.id };
}

/** Creates a project here and pushes it to the server, as OWNER. */
async function pushedProject(nebi: Nebi, name: string) {
  await nebi.connectToTeamServer(OWNER);
  const client = await nebi.api();
  const { project, job } = await nebi.createProject(name);
  await nebi.waitForJob(job.id);
  const push = await ok<{ job: { id: string } }>(
    await client.post(`projects/${project.id}/push`, {
      data: { server_name: name },
    }),
  );
  await nebi.waitForJob(push.job.id);
  const detail = await ok<{
    server_links: { server_project_id: string; active: boolean }[];
  }>(await client.get(`projects/${project.id}`));
  const link = detail.server_links.find((l) => l.active);
  expect(link).toBeTruthy();
  return { project, serverProjectId: link?.server_project_id as string };
}

async function openShare(page: Page, projectId: string, name: string) {
  await page.goto(`/projects/${projectId}`);
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible();
  const share = page.getByRole('button', { name: 'Share' });
  await expect(share).toBeEnabled();
  await share.click();
  const dialog = page.getByRole('dialog', { name: `Share ${name}` });
  await expect(dialog).toBeVisible();
  return dialog;
}

const rowOf = (dialog: ReturnType<Page['getByRole']>, name: string) =>
  dialog.getByRole('listitem').filter({ hasText: name });

test('an owner shares with a user and a group, changes and removes access, and is refused lowering the last owner @a11y', async ({
  page,
  nebi,
}) => {
  await cleanUp(nebi);
  const { pat, patId } = await registerTeammates(nebi);
  const name = 'e2e-acc-alpha';
  const { project, serverProjectId } = await pushedProject(nebi, name);
  const owner = await teamServer(nebi, OWNER);
  const sharesOnServer = async () => {
    const list = await ok<{
      shares: { subject: { name: string }; role: string }[];
    }>(await owner.get(`projects/${serverProjectId}/access`));
    return list.shares.map((s) => `${s.subject.name}:${s.role}`);
  };

  await nebi.signIn(page);
  const dialog = await openShare(page, project.id, name);
  await expect(
    dialog.getByText(
      'People and groups you add can open this project on the server.',
    ),
  ).toBeVisible();
  await expect(rowOf(dialog, `${OWNER} (you)`)).toContainText('Owner');
  // The last owner's row has no menu.
  await expect(rowOf(dialog, OWNER).getByRole('button')).toHaveCount(0);
  for (const theme of ['dark', 'light'] as const) {
    await page.emulateMedia({ colorScheme: theme });
    await expectResolvedTheme(page, theme);
    await expectNoCriticalOrSeriousA11yViolations(page);
  }

  const field = dialog.getByLabel('Add people or groups');
  const notifications = page.getByRole('region', { name: 'Notifications' });

  // Give pat Can view.
  await field.fill('e2e-acc-p');
  await page.getByRole('option', { name: PAT }).click();
  await dialog.getByRole('button', { name: 'Share', exact: true }).click();
  await expect(notifications).toContainText(`Shared ${name}`);
  await expect(notifications).toContainText(`${PAT} can now view this project.`);
  await expect(rowOf(dialog, PAT)).toContainText('Can view');

  // Give the group Can edit.
  await field.fill('e2e-acc-t');
  await page.getByRole('option', { name: new RegExp(TEAM) }).click();
  await dialog.getByRole('button', { name: 'Role for who you add: Can view' }).click();
  await page.getByRole('menuitemcheckbox', { name: /Can edit/ }).click();
  await page.keyboard.press('Escape');
  await dialog.getByRole('button', { name: 'Share', exact: true }).click();
  await expect(notifications).toContainText(`${TEAM} can now edit this project.`);
  await expect(rowOf(dialog, TEAM)).toContainText('Group');
  await expect(
    rowOf(dialog, TEAM).getByRole('button', { name: `Access for ${TEAM}: Can edit` }),
  ).toBeVisible();

  // Change pat to Can edit, then remove the group.
  await rowOf(dialog, PAT)
    .getByRole('button', { name: `Access for ${PAT}: Can view` })
    .click();
  await page.getByRole('menuitemcheckbox', { name: /Can edit/ }).click();
  await expect(notifications).toContainText('Access updated');
  await expect(notifications).toContainText(`${PAT} can now edit ${name}.`);
  await page.keyboard.press('Escape');
  await rowOf(dialog, TEAM)
    .getByRole('button', { name: `Access for ${TEAM}: Can edit` })
    .click();
  await page.getByRole('menuitem', { name: 'Remove access' }).click();
  await expect(notifications).toContainText(`${TEAM} can no longer open ${name}.`);
  await expect(rowOf(dialog, TEAM)).toHaveCount(0);
  expect(await sharesOnServer()).toEqual([`${OWNER}:owner`, `${PAT}:edit`]);

  // Make pat an owner too; then, from pat's machine, pat gives it up. The
  // dialog still shows two owners, and the server refuses lowering the
  // last one, in the error map's words.
  await rowOf(dialog, PAT)
    .getByRole('button', { name: `Access for ${PAT}: Can edit` })
    .click();
  await page.getByRole('menuitemcheckbox', { name: /Owner/ }).click();
  await expect(notifications).toContainText(`${PAT} is now an owner of ${name}.`);
  await page.keyboard.press('Escape');
  await expect(rowOf(dialog, OWNER).getByRole('button')).toHaveCount(1);
  const gaveUp = await pat.delete(
    `projects/${serverProjectId}/access/user/${patId}`,
  );
  // The answer says what the write did (and the access after it, when
  // pat can still view the project).
  expect(gaveUp.status()).toBe(200);
  expect(await gaveUp.json()).toMatchObject({
    changed: true,
    previous_role: 'owner',
  });
  await rowOf(dialog, OWNER)
    .getByRole('button', { name: `Access for ${OWNER}: Owner` })
    .click();
  await page.getByRole('menuitemcheckbox', { name: /Can edit/ }).click();
  await expect(rowOf(dialog, OWNER).getByRole('alert')).toHaveText(LAST_OWNER);
  // The list is read again: pat is gone, and the owner is the last one.
  await expect(rowOf(dialog, PAT)).toHaveCount(0);
  await expect(rowOf(dialog, OWNER).getByRole('button')).toHaveCount(0);
  expect(await sharesOnServer()).toEqual([`${OWNER}:owner`]);
  await dialog.getByRole('button', { name: 'Done' }).click();
  await expect(dialog).toBeHidden();

  // The same dialog from the Server page's row menu.
  await page.getByRole('banner').getByRole('link', { name: 'Server', exact: true }).click();
  await page
    .getByRole('button', { name: 'Refresh the server’s project list' })
    .click();
  const more = page.getByRole('button', { name: `More actions for ${name}` });
  await more.click();
  await page.getByRole('menuitem', { name: 'Manage access' }).click();
  const fromServer = page.getByRole('dialog', { name: `Share ${name}` });
  await expect(rowOf(fromServer, `${OWNER} (you)`)).toContainText('Owner');
  await expectNoCriticalOrSeriousA11yViolations(page);
  await fromServer.getByRole('button', { name: 'Done' }).click();
  await expect(fromServer).toBeHidden();
  await expect(more).toBeFocused();

  expect(unexpected()).toEqual([]);
});

test('a Can view user sees the read-only form and removes their own access', async ({
  page,
  nebi,
}) => {
  await cleanUp(nebi);
  await registerTeammates(nebi);
  const name = 'e2e-acc-beta';
  const { project } = await pushedProject(nebi, name);
  const client = await nebi.api();
  const { users } = await ok<{ users: { id: string; username: string }[] }>(
    await client.get(`server/users?search=${PAT}`),
  );
  const patId = users.find((u) => u.username === PAT)?.id;
  await ok(
    await client.put(`projects/${project.id}/access/user/${patId}`, {
      data: { role: 'view' },
    }),
  );
  // This machine is now pat's: the project stays linked to the same server.
  await nebi.connectToTeamServer(PAT);

  await nebi.signIn(page);
  const dialog = await openShare(page, project.id, name);
  await expect(
    dialog.getByText('Only owners and server admins can change who has access.'),
  ).toBeVisible();
  await expect(dialog.getByLabel('Add people or groups')).toHaveCount(0);
  await expect(rowOf(dialog, OWNER)).toContainText('Owner');
  await expect(rowOf(dialog, OWNER).getByRole('button')).toHaveCount(0);
  await expectNoCriticalOrSeriousA11yViolations(page);

  // Pat's own row offers only Remove access.
  await rowOf(dialog, `${PAT} (you)`)
    .getByRole('button', { name: `Access for ${PAT}: Can view` })
    .click();
  const menu = page.getByRole('menu');
  await expect(menu.getByRole('menuitemcheckbox')).toHaveCount(0);
  await menu.getByRole('menuitem', { name: 'Remove access' }).click();

  // The dialog closes, with no Undo, and the link says access was removed.
  await expect(dialog).toBeHidden();
  const notifications = page.getByRole('region', { name: 'Notifications' });
  await expect(notifications).toContainText(`You can no longer open ${name}.`);
  await expect(notifications.getByRole('button', { name: 'Undo' })).toHaveCount(0);
  const share = page.getByRole('button', { name: 'Share' });
  await expect(share).toBeDisabled();
  await share.locator('..').hover();
  await expect(page.getByRole('tooltip')).toContainText(DENIED);

  expect(unexpected()).toEqual([]);
});
