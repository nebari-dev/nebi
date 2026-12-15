// Versions of a project (part 4 of https://github.com/nebari-dev/nebi/issues/740)
// against a real nebi-web with the stand-in pixi: a new version from the
// form, its install, and uninstalling and deleting it.
import { expectNoCriticalOrSeriousA11yViolations } from '../e2e/helpers';
import { expect, test } from './fixtures';

const problems: string[] = [];
test.beforeEach(({ page }) => {
  problems.length = 0;
  // The stand-in pixi writes an empty pixi.lock, so the project page's
  // request for the resolved packages is refused (invalid_lock, 422). That
  // one is expected; any other 422 is a problem.
  page.on('console', (message) => {
    if (message.type() === 'error' && !message.text().includes('status of 422')) {
      problems.push(message.text());
    }
  });
  page.on('pageerror', (error) => problems.push(error.message));
  page.on('response', (response) => {
    if (response.status() === 404) problems.push(`404 ${response.url()}`);
    if (response.status() === 422 && !/\/packages(\?|$)/.test(response.url())) {
      problems.push(`422 ${response.url()}`);
    }
  });
});

// Each test deletes the projects it made, so the next spec starts with none
// (shell.spec.ts expects an empty list).
const made: string[] = [];
test.afterEach(async ({ nebi }) => {
  const client = await nebi.api();
  for (const id of made.splice(0)) await client.delete(`projects/${id}`);
});

test('a new version from the form, its install, and its delete', async ({
  page,
  nebi,
}) => {
  await nebi.signIn(page);
  const { project, job } = await nebi.createProject('e2e-versions');
  made.push(project.id);
  await nebi.waitForJob(job.id);
  await page.goto(`/projects/${project.id}`);
  const first = page.getByRole('region', { name: /^“First version” \(/ });
  await expect(first).toBeVisible();

  // The form starts from the version; leaving with changes asks first.
  await first.getByRole('link', { name: 'Create new version' }).click();
  await expect(
    page.getByRole('heading', { level: 1, name: 'New version of e2e-versions' }),
  ).toBeVisible();
  await expect(
    page.getByRole('button', { name: 'Remove linux-64 · Linux' }),
  ).toBeVisible();
  await page.getByRole('textbox', { name: 'Package name' }).fill('numpy');
  await page.getByRole('button', { name: 'Add package' }).click();
  await expect(page.getByRole('textbox', { name: 'Description' })).toHaveValue(
    'Added numpy',
  );
  await page.getByRole('button', { name: 'Cancel' }).click();
  const discard = page.getByRole('dialog', { name: 'Discard new version?' });
  await expect(discard).toBeVisible();
  await discard.getByRole('button', { name: 'Go back' }).click();

  // A description is required.
  await page.getByRole('textbox', { name: 'Description' }).fill('');
  await page.getByRole('button', { name: 'Create version' }).click();
  await expect(page.getByText('Enter a description.')).toBeVisible();
  await page.getByRole('textbox', { name: 'Description' }).fill('Added numpy');
  await page.getByRole('button', { name: 'Create version' }).click();

  // The solve is a job; the page goes back to the project, and the new
  // version shows up when it is recorded.
  await expect(page).toHaveURL(new RegExp(`/projects/${project.id}$`));
  const history = page.getByRole('navigation', { name: 'Version history' });
  await expect(history.getByRole('link')).toHaveCount(2, { timeout: 30_000 });
  await history.getByRole('link', { name: /Added numpy/ }).click();
  const added = page.getByRole('region', { name: /^“Added numpy” \(/ });
  await expect(added.getByRole('cell', { name: 'numpy' })).toBeVisible();

  // Install it: a job, watched by its toast.
  await added.getByRole('button', { name: 'Install' }).click();
  await expect(page.getByText('Version installed').first()).toBeVisible({
    timeout: 30_000,
  });

  await expect(added.getByText('Installed', { exact: true })).toBeVisible();

  // Delete it: the newest version and installed, so it is uninstalled first.
  await added
    .getByRole('button', { name: 'Uninstall and delete version' })
    .click();
  const dialog = page.getByRole('dialog', {
    name: 'Uninstall and delete this version?',
  });
  await dialog.getByRole('button', { name: 'Uninstall and delete' }).click();
  await expect(history.getByRole('link')).toHaveCount(1);
  await expect(
    page.getByRole('region', { name: /^“First version” \(/ }),
  ).toBeVisible();
  expect(problems).toEqual([]);
});

test('the new-version page passes axe in light and dark @a11y', async ({
  page,
  nebi,
}) => {
  await nebi.signIn(page);
  const { project, job } = await nebi.createProject('e2e-versions-a11y');
  made.push(project.id);
  await nebi.waitForJob(job.id);
  for (const theme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: theme });
    await page.goto(`/projects/${project.id}/versions/new`);
    await expect(
      page.getByRole('heading', { level: 1, name: 'New version of e2e-versions-a11y' }),
    ).toBeVisible();
    await expectNoCriticalOrSeriousA11yViolations(page);
    await page.getByRole('button', { name: 'Open in TOML editor' }).click();
    await expect(page.getByRole('textbox', { name: 'pixi.toml' })).toBeVisible();
    await expectNoCriticalOrSeriousA11yViolations(page);
  }
  expect(problems).toEqual([]);
});
