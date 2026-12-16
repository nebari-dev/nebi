// Creating a project (/projects/new) against a real nebi-web with the
// pixi stand-in: from the form, from the pixi.toml editor with install,
// the refusals the API makes for a name and a path, the discard question,
// and axe in light and dark. Names are unique to this file, because every
// spec shares one nebi-web.
import type { Page } from '@playwright/test';
import { expectNoCriticalOrSeriousA11yViolations } from '../e2e/helpers';
import { expect, test } from './fixtures';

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

// The projects this file makes are deleted after each test (their records;
// the files stay in the setup's temporary directory), so the specs that
// expect an empty list still find one.
test.afterEach(async ({ nebi }) => {
  const client = await nebi.api();
  const { projects } = (await (await client.get('projects')).json()) as {
    projects: { id: string; name: string }[];
  };
  for (const p of projects.filter((p) => p.name.startsWith('e2e-create-'))) {
    const answer = await client.delete(`projects/${p.id}`);
    expect(answer.ok(), await answer.text()).toBe(true);
  }
});

/** The refusals this file makes on purpose show as failed requests. */
const unexpected = () =>
  problems.filter((p) => !/the server responded with a status of 409/.test(p));

async function openCreate(page: Page, query = '') {
  await page.goto(`/projects/new${query}`);
  await expect(
    page.getByRole('heading', { level: 1, name: 'New project' }),
  ).toBeVisible();
}

interface ProjectSummary {
  id: string;
  name: string;
  path: string;
  state: string;
}

test('create a project from the form, then it opens with its first version', async ({
  page,
  nebi,
}) => {
  await nebi.signIn(page);
  await openCreate(page);

  await page.getByRole('textbox', { name: 'Project name' }).fill('e2e-create-form');
  // The path left blank shows where the project goes.
  await expect(
    page.getByRole('textbox', { name: 'Path (optional)' }),
  ).toHaveAttribute('placeholder', /e2e-create-form$/);
  await page.getByRole('textbox', { name: 'Package name' }).fill('numpy');
  await page.getByPlaceholder('e.g. 1.0').fill('2.0');
  await page.getByRole('button', { name: 'Add package' }).click();
  await expect(
    page.getByRole('textbox', { name: 'Version for numpy' }),
  ).toHaveValue('2.0');
  await page.getByRole('textbox', { name: 'Description' }).fill('First cut');
  await page.getByRole('button', { name: 'Create', exact: true }).click();

  await expect(page).toHaveURL(/\/projects\/[0-9a-f-]{36}$/);
  await expect(
    page.getByRole('heading', { level: 1, name: 'e2e-create-form' }),
  ).toBeVisible();
  await expect(page.getByText('e2e-create-form created')).toBeVisible();
  await expect(
    page.getByText(
      'Its first version is saved on this machine. Install it when you need it.',
    ),
  ).toBeVisible();

  const client = await nebi.api();
  const { projects } = (await (await client.get('projects')).json()) as {
    projects: ProjectSummary[];
  };
  const created = projects.find((p) => p.name === 'e2e-create-form');
  expect(created).toBeDefined();
  const versions = (await (
    await client.get(`projects/${created?.id}/versions`)
  ).json()) as { versions: { description: string }[] };
  expect(versions.versions.map((v) => v.description)).toEqual(['First cut']);
  const manifest = await (
    await client.get(`projects/${created?.id}/versions/latest/pixi.toml`)
  ).text();
  expect(manifest).toContain('numpy = ">=2.0"');
  expect(problems).toEqual([]);
});

test('create and install from the pixi.toml editor, with a tag', async ({
  page,
  nebi,
}) => {
  await nebi.signIn(page);
  await openCreate(page, '?mode=toml');
  await page.getByRole('textbox', { name: 'Project name' }).fill('e2e-create-toml');
  const editor = page.getByRole('textbox', { name: 'pixi.toml' });
  await expect(editor).toHaveValue(/name = "e2e-create-toml"/);
  await editor.fill(`[workspace]
name = "e2e-create-toml"
channels = ["conda-forge"]
platforms = ["linux-64", "osx-arm64"]

[dependencies]
python = ">=3.12"
`);
  const tags = page.getByRole('combobox', { name: 'Tags (optional)' });
  await tags.fill('stable');
  await tags.press('Tab');
  // The list stays open, as in the prototype, and hides the page from
  // assistive technology until it closes.
  await tags.press('Escape');
  await expect(page.getByRole('button', { name: 'Remove stable' })).toBeVisible();
  await page.getByRole('button', { name: 'Create and install' }).click();

  await expect(page).toHaveURL(/\/projects\/[0-9a-f-]{36}$/);
  await expect(page.getByText('e2e-create-toml created')).toBeVisible();
  // The toast hands off to the page's install strip when a poll sees the
  // job reach its install, or else says the install is done: which one
  // depends on how fast the install runs.
  await expect(
    page.getByText(
      /^Its first version is saved( and installed\.|\. Installing it now\.)$/,
    ),
  ).toBeVisible();

  const client = await nebi.api();
  const id = page.url().split('/').pop();
  const read = async () =>
    (await (await client.get(`projects/${id}`)).json()) as {
      installed_version_id?: string | null;
      state?: string;
    };
  // The version was installed.
  await expect.poll(async () => (await read()).state).toBe('installed');
  expect((await read()).installed_version_id).toBeTruthy();
  const tag = await client.get(`projects/${id}/tags/stable`);
  expect(tag.ok()).toBe(true);
  expect(problems).toEqual([]);
});

test('a taken name and a path that is another project’s are refused at their fields', async ({
  page,
  nebi,
}) => {
  const { project, job } = await nebi.createProject('e2e-create-taken');
  await nebi.waitForJob(job.id);
  const client = await nebi.api();
  const existing = (await (
    await client.get(`projects/${project.id}`)
  ).json()) as ProjectSummary;

  await nebi.signIn(page);
  await openCreate(page);
  const name = page.getByRole('textbox', { name: 'Project name' });
  await name.fill('e2e-create-taken');
  await expect(
    page.getByText('A project with that name already exists.'),
  ).toBeVisible();
  await expect(name).toHaveAttribute('aria-invalid', 'true');

  await name.fill('e2e-create-elsewhere');
  await expect(name).not.toHaveAttribute('aria-invalid', 'true');
  await page
    .getByRole('textbox', { name: 'Path (optional)' })
    .fill(existing.path);
  await page.getByRole('button', { name: 'Create', exact: true }).click();
  await expect(
    page.getByText('That folder holds another project, or is inside one.'),
  ).toBeVisible();
  await expect(page).toHaveURL(/\/projects\/new$/);
  expect(unexpected()).toEqual([]);
});

test('leaving with changes asks first', async ({ page, nebi }) => {
  await nebi.signIn(page);
  await openCreate(page);
  const name = page.getByRole('textbox', { name: 'Project name' });
  await name.fill('e2e-create-discard');
  const cancel = page.getByRole('button', { name: 'Cancel' });
  await cancel.click();
  const dialog = page.getByRole('dialog', { name: 'Discard new project?' });
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText('Any filled data will be discarded.');
  await dialog.getByRole('button', { name: 'Go back' }).click();
  await expect(dialog).toBeHidden();
  await expect(cancel).toBeFocused();
  await expect(name).toHaveValue('e2e-create-discard');

  // The browser's history buttons ask too: leave by the top bar while
  // the form is clean, come back, change it, and go forward again.
  await name.fill('');
  await page.getByRole('banner').getByRole('link', { name: 'Jobs' }).click();
  await expect(page).toHaveURL(/\/jobs$/);
  await page.goBack();
  await expect(page).toHaveURL(/\/projects\/new$/);
  await page
    .getByRole('textbox', { name: 'Project name' })
    .fill('e2e-create-discard');
  await page.goForward();
  await expect(dialog).toBeVisible();
  await dialog.getByRole('button', { name: 'Discard' }).click();
  await expect(page).toHaveURL(/\/jobs$/);
  expect(problems).toEqual([]);
});

test('the create page passes axe in light and dark @a11y', async ({
  page,
  nebi,
}) => {
  await nebi.signIn(page);
  for (const theme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: theme });
    for (const query of ['', '?mode=toml']) {
      await openCreate(page, query);
      await page.getByRole('button', { name: 'Create', exact: true }).click();
      await expect(page.getByText('Enter a project name.')).toBeVisible();
      await expectNoCriticalOrSeriousA11yViolations(page);
    }
  }
  expect(problems).toEqual([]);
});
