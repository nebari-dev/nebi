// The Registries page and importing from a registry, against the real
// nebi-web of the setup (see fixtures.ts). The tests that publish and
// import need a registry: set NEBI_E2E_REGISTRY to the address of a
// throwaway one, such as
//
//   docker run --rm -p 127.0.0.1:18560:5000 registry:2
//   NEBI_E2E_REGISTRY=http://127.0.0.1:18560 npm run test:e2e:client
//
// Without it those tests are skipped. Every test removes the registries
// and projects it made: the shell's test, which runs later, expects none.
import type { APIRequestContext, Page } from '@playwright/test';
import { expectNoCriticalOrSeriousA11yViolations } from '../e2e/helpers';
import { expect, test } from './fixtures';

const REGISTRY = process.env.NEBI_E2E_REGISTRY ?? '';

// Every console error and uncaught error of the page fails the test, but
// for the refusals the tests ask for on purpose.
const problems: string[] = [];
test.beforeEach(({ page }) => {
  problems.length = 0;
  page.on('console', (message) => {
    if (message.type() === 'error') problems.push(message.text());
  });
  page.on('pageerror', (error) => problems.push(error.message));
});
const unexpected = () =>
  problems.filter((p) => !/the server responded with a status of 4\d\d|502/.test(p));

async function removeEverything(api: APIRequestContext) {
  const registries = (await (await api.get('registries')).json()) as {
    registries: { id: string }[];
  };
  for (const r of registries.registries ?? []) {
    await api.delete(`registries/${r.id}`);
  }
  const projects = (await (await api.get('projects')).json()) as {
    projects: { id: string }[];
  };
  for (const p of projects.projects ?? []) {
    await api.delete(`projects/${p.id}`);
  }
}

test.afterEach(async ({ nebi }) => {
  await removeEverything(await nebi.api());
});

async function openRegistries(page: Page) {
  await page.getByRole('banner').getByRole('link', { name: 'Registries' }).click();
  await expect(
    page.getByRole('heading', { level: 1, name: 'Registries' }),
  ).toBeVisible();
}

test('add, edit, test, refuse a taken name, and remove a registry', async ({
  page,
  nebi,
}) => {
  await nebi.signIn(page);
  await openRegistries(page);
  await expect(
    page.getByRole('heading', { name: 'No registries yet' }),
  ).toBeVisible();

  // Add one: nothing listens at its address.
  await page.getByRole('button', { name: 'Add a registry' }).click();
  let dialog = page.getByRole('dialog', { name: 'Add a registry' });
  await expect(
    dialog.getByText(
      'Kept encrypted in Nebi’s data folder. Nebi never shows it again.',
    ),
  ).toBeVisible();
  await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('E2E nowhere');
  await dialog
    .getByRole('textbox', { name: 'Address' })
    .fill('http://127.0.0.1:18569/team');
  await dialog.getByRole('textbox', { name: 'Username' }).fill('robot');
  await dialog.getByLabel('Password or token').fill('e2e-secret');
  await dialog.getByRole('button', { name: 'Add registry' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText('Registry added')).toBeVisible();
  const table = page.getByRole('table', { name: 'Registries' });
  const row = table.getByRole('row', { name: /E2E nowhere/ });
  await expect(row).toContainText('http://127.0.0.1:18569/team');
  await expect(row).toContainText('robot');
  await expect(row).toContainText('Saved');
  // The secret is never sent back.
  const listed = await (await (await nebi.api()).get('registries')).text();
  expect(listed).not.toContain('e2e-secret');

  // The same name again is refused at the name.
  await page.getByRole('button', { name: 'Add a registry' }).click();
  dialog = page.getByRole('dialog', { name: 'Add a registry' });
  await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('E2E nowhere');
  await dialog.getByRole('textbox', { name: 'Address' }).fill('quay.io');
  await dialog.getByRole('button', { name: 'Add registry' }).click();
  await expect(dialog.getByRole('textbox', { name: 'Name', exact: true })).toHaveAttribute(
    'aria-invalid',
    'true',
  );
  await expect(
    dialog.getByText('A registry with that name already exists.'),
  ).toBeVisible();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(dialog).toHaveCount(0);

  // Test: it cannot be reached.
  await row.getByRole('button', { name: 'Test connection' }).click();
  await expect(
    page.getByText('Couldn’t connect to 127.0.0.1:18569').first(),
  ).toBeVisible({ timeout: 30_000 });

  // Edit: the address stays, the name and the username change.
  const more = page.getByRole('button', { name: 'More actions for E2E nowhere' });
  await more.click();
  await page.getByRole('menuitem', { name: 'Edit' }).click();
  dialog = page.getByRole('dialog', { name: 'Edit E2E nowhere' });
  await expect(dialog.getByRole('textbox', { name: 'Address' })).toHaveValue(
    'http://127.0.0.1:18569',
  );
  await expect(dialog.getByLabel('New password or token')).toHaveValue('');
  await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('E2E elsewhere');
  await dialog.getByRole('textbox', { name: 'Username' }).fill('robot2');
  await dialog.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText('E2E elsewhere saved')).toBeVisible();
  await expect(table.getByRole('row', { name: /E2E elsewhere/ })).toContainText(
    'robot2',
  );

  // Remove it.
  await page
    .getByRole('button', { name: 'More actions for E2E elsewhere' })
    .click();
  await page.getByRole('menuitem', { name: 'Remove' }).click();
  dialog = page.getByRole('dialog', { name: 'Remove E2E elsewhere?' });
  await dialog.getByRole('button', { name: 'Remove registry' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(
    page.getByRole('heading', { name: 'No registries yet' }),
  ).toBeVisible();
  expect(unexpected()).toEqual([]);
});

test('import refuses an address that is not a reference', async ({
  page,
  nebi,
}) => {
  await nebi.signIn(page);
  await openRegistries(page);
  await page.getByRole('button', { name: 'Import from registry' }).click();
  const dialog = page.getByRole('dialog', { name: 'Import from registry' });
  await dialog.getByRole('textbox', { name: 'Address' }).fill('Not A Reference');
  await expect(
    dialog.getByText('That isn’t a valid repository, tag or address.'),
  ).toBeVisible();
  await expect(
    dialog.getByRole('button', { name: 'Import and install' }),
  ).toBeDisabled();
  await page.keyboard.press('Escape');
  await expect(dialog).toHaveCount(0);
  await expect(
    page.getByRole('button', { name: 'Import from registry' }),
  ).toBeFocused();
});

test('import a version published to a registry, browsing it', async ({
  page,
  nebi,
}) => {
  test.skip(!REGISTRY, 'NEBI_E2E_REGISTRY is not set');
  test.setTimeout(120_000);
  const api = await nebi.api();
  const host = new URL(REGISTRY).host;

  // A registry and a project, published through the API (the test after
  // this one publishes through the project page).
  const added = await api.post('registries', {
    data: { name: 'E2E local', url: `${REGISTRY}/e2e` },
  });
  expect(added.ok(), await added.text()).toBe(true);
  const registry = (await added.json()) as { id: string };
  const { project, job } = await nebi.createProject('e2e-published');
  await nebi.waitForJob(job.id);
  const published = await api.post(
    `projects/${project.id}/versions/latest/publish`,
    {
      data: {
        targets: [
          { registry_id: registry.id, repository: 'e2e/e2e-published', tag: 'v1' },
        ],
      },
    },
  );
  expect(published.ok(), await published.text()).toBe(true);
  await nebi.waitForJob(((await published.json()) as { job: { id: string } }).job.id);

  await nebi.signIn(page);
  await openRegistries(page);
  await page.getByRole('button', { name: 'Import from registry' }).click();
  const dialog = page.getByRole('dialog', { name: 'Import from registry' });
  await expect(dialog.getByRole('combobox', { name: 'Registry' })).toContainText(
    `E2E local (${host})`,
  );
  await dialog.getByRole('combobox', { name: 'Repository' }).click();
  await page.getByRole('option', { name: 'e2e/e2e-published' }).click();
  await dialog.getByRole('combobox', { name: 'Tag' }).click();
  await page.getByRole('option', { name: 'v1' }).click();
  // The bundle's name is taken here, so the import needs another.
  const name = dialog.getByRole('textbox', { name: 'Project name' });
  await expect(name).toHaveValue('e2e-published');
  await expect(
    dialog.getByText('A project with that name already exists.'),
  ).toBeVisible();
  await name.fill('e2e-imported');
  const importOnly = dialog.getByRole('button', { name: 'Import', exact: true });
  await expect(importOnly).toBeEnabled();
  await importOnly.click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText('e2e-imported imported')).toBeVisible({
    timeout: 60_000,
  });
  const projects = (await (await api.get('projects')).json()) as {
    projects: { name: string }[];
  };
  expect(projects.projects.map((p) => p.name).sort()).toEqual([
    'e2e-imported',
    'e2e-published',
  ]);
  expect(unexpected()).toEqual([]);
});

test('publish a version from the project page, and see where it is published', async ({
  page,
  nebi,
}) => {
  test.skip(!REGISTRY, 'NEBI_E2E_REGISTRY is not set');
  test.setTimeout(120_000);
  const api = await nebi.api();
  const host = new URL(REGISTRY).host;

  const added = await api.post('registries', {
    data: { name: 'E2E local', url: `${REGISTRY}/e2e` },
  });
  expect(added.ok(), await added.text()).toBe(true);
  const { project, job } = await nebi.createProject('e2e-publish-ui');
  await nebi.waitForJob(job.id);

  await nebi.signIn(page);
  await page.goto(`projects/${project.id}`);
  await page.getByRole('button', { name: 'Publish' }).click();
  const dialog = page.getByRole('dialog', { name: 'Publish this version' });
  const toggle = dialog.getByRole('switch', { name: 'E2E local' });
  await expect(toggle).not.toBeChecked();
  await toggle.click();
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText(`Published to ${host}`).first()).toBeVisible({
    timeout: 60_000,
  });

  // The badge in the version's row and by its title, and the reference in
  // the line under the title.
  const rail = page.getByRole('navigation', { name: 'Version history' });
  await expect(rail.getByText('Published')).toBeVisible();
  await expect(
    page.getByText(new RegExp(`Published to ${host.replace(/\./g, '\\.')}/e2e/`)),
  ).toBeVisible();

  // The registry holds it: the publication is recorded as published.
  const list = (await (
    await api.get(`projects/${project.id}/publications`)
  ).json()) as { publications: { status: string; host: string }[] };
  expect(list.publications.map((p) => [p.host, p.status])).toEqual([
    [host, 'published'],
  ]);
  expect(unexpected()).toEqual([]);
});

test('the Publish dialog keeps a long reference inside itself', async ({
  page,
  nebi,
}) => {
  const api = await nebi.api();
  const added = await api.post('registries', {
    data: {
      name: 'E2E long',
      url: 'registry.example.com/an-organization-with-a-long-name/and-a-team-with-a-longer-name-still',
    },
  });
  expect(added.ok(), await added.text()).toBe(true);
  const { project, job } = await nebi.createProject('e2e-publish-long');
  await nebi.waitForJob(job.id);

  await nebi.signIn(page);
  await page.goto(`projects/${project.id}`);
  await page.getByRole('button', { name: 'Publish' }).click();
  const dialog = page.getByRole('dialog', { name: 'Publish this version' });
  await dialog.getByRole('switch', { name: 'E2E long' }).click();
  await expect(
    dialog.getByText(/and-a-team-with-a-longer-name-still\/e2e-publish-long:/),
  ).toBeVisible();

  // Nothing is wider than the dialog, and its title and buttons are in it.
  const box = await dialog.boundingBox();
  if (!box) throw new Error('the dialog has no box');
  expect(
    await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth),
  ).toBe(true);
  for (const inside of [
    dialog.getByRole('heading', { name: 'Publish this version' }),
    dialog.getByRole('button', { name: 'Save' }),
    dialog.getByRole('button', { name: 'Cancel' }),
  ]) {
    const b = await inside.boundingBox();
    if (!b) throw new Error('an element of the dialog has no box');
    expect(b.x).toBeGreaterThanOrEqual(box.x);
    expect(b.x + b.width).toBeLessThanOrEqual(box.x + box.width);
  }
  expect(unexpected()).toEqual([]);
});

test('the Registries page and its dialogs pass axe in light and dark @a11y', async ({
  page,
  nebi,
}) => {
  await nebi.signIn(page);
  await openRegistries(page);
  for (const theme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: theme });
    await page.reload();
    await expect(
      page.getByRole('heading', { name: 'No registries yet' }),
    ).toBeVisible();
    await expectNoCriticalOrSeriousA11yViolations(page);
  }
  const added = await (await nebi.api()).post('registries', {
    data: { name: 'E2E axe', url: 'ghcr.io/nebari-dev', username: 'robot' },
  });
  expect(added.ok(), await added.text()).toBe(true);
  for (const theme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: theme });
    await page.reload();
    await expect(page.getByRole('table', { name: 'Registries' })).toBeVisible();
    await expectNoCriticalOrSeriousA11yViolations(page);
    for (const open of ['Add a registry', 'Import from registry'] as const) {
      await page.getByRole('button', { name: open }).click();
      const dialog = page.getByRole('dialog', { name: open });
      await expect(dialog).toBeVisible();
      await expectNoCriticalOrSeriousA11yViolations(page);
      await page.keyboard.press('Escape');
      await expect(dialog).toHaveCount(0);
    }
    for (const item of ['Edit', 'Remove'] as const) {
      await page.getByRole('button', { name: 'More actions for E2E axe' }).click();
      await page.getByRole('menuitem', { name: item }).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog).toBeVisible();
      await expectNoCriticalOrSeriousA11yViolations(page);
      await page.keyboard.press('Escape');
      await expect(dialog).toHaveCount(0);
    }
  }
  expect(unexpected()).toEqual([]);
});
