// The Jobs pages against a real nebi-web. The stand-in for pixi
// (internal/client/sdk/exec/fakepixi) finishes at once, unless the
// project's directory holds .e2e-hold: then an install keeps running,
// writing a line of output every 200 ms, until the file is removed, or
// fails once .e2e-fail is there. That is how these tests see a job while
// it runs.
import { readFileSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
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
});

interface Job {
  id: string;
  status: string;
}

// Every spec shares one nebi-web, and shell.spec.ts expects no projects:
// each test deletes the projects it made (their records; the jobs stay).
const made: string[] = [];
test.afterEach(async ({ nebi }) => {
  const client = await nebi.api();
  for (const id of made.splice(0)) {
    // A job that is still ending keeps the project busy for a moment.
    await expect
      .poll(async () => (await client.delete(`projects/${id}`)).status(), {
        timeout: 30_000,
      })
      .toBe(204);
  }
});

/** A project with its first version, and its directory. */
async function project(nebi: Nebi, name: string) {
  const { project, job } = await nebi.createProject(name);
  made.push(project.id);
  await nebi.waitForJob(job.id);
  const client = await nebi.api();
  const detail = (await (await client.get(`projects/${project.id}`)).json()) as {
    path: string;
  };
  return { ...project, dir: detail.path, createJob: job };
}

/** Starts an install that keeps running until release() is called. */
async function heldInstall(client: APIRequestContext, id: string, dir: string) {
  writeFileSync(path.join(dir, '.e2e-hold'), '');
  const response = await client.post(`projects/${id}/install`, { data: {} });
  expect(response.ok(), await response.text()).toBe(true);
  const { job } = (await response.json()) as { job: Job };
  return {
    job,
    release: () => rmSync(path.join(dir, '.e2e-hold'), { force: true }),
    fail: () => writeFileSync(path.join(dir, '.e2e-fail'), ''),
    cleanUp: () => {
      rmSync(path.join(dir, '.e2e-hold'), { force: true });
      rmSync(path.join(dir, '.e2e-fail'), { force: true });
    },
  };
}

async function waitForStatus(
  client: APIRequestContext,
  id: string,
  status: RegExp,
) {
  await expect
    .poll(
      async () =>
        ((await (await client.get(`jobs/${id}`)).json()) as Job).status,
      { timeout: 30_000 },
    )
    .toMatch(status);
}

async function openJobs(page: Page) {
  await page.goto('/jobs');
  await expect(page.getByRole('heading', { level: 1, name: 'Jobs' })).toBeVisible();
  await expect(page.getByRole('table')).toBeVisible();
}

test('the list: each job, its filters, search and sort, and a job’s page', async ({
  page,
  nebi,
}) => {
  const alpha = await project(nebi, 'e2e-jobs-list-alpha');
  await nebi.signIn(page);
  await openJobs(page);

  // The create job, named by the version it recorded.
  const row = page.getByRole('row').filter({
    has: page.getByRole('link', { name: alpha.name, exact: true }),
  });
  const title = row.getByRole('link', { name: /^Create project “First version” \([0-9a-f]{7}\)$/ });
  await expect(title).toBeVisible();
  await expect(row.getByText('Succeeded')).toBeVisible();
  await expect(row.getByRole('link', { name: alpha.name })).toHaveAttribute(
    'href',
    `/projects/${alpha.id}`,
  );

  // Status, type and project filters.
  await page.getByRole('button', { name: 'Status: All. Change filter' }).click();
  await page.getByRole('menuitemradio', { name: 'Failed' }).click();
  await page.getByRole('combobox', { name: 'Project: All. Change filter' }).click();
  await page.getByRole('combobox', { name: 'Search projects' }).fill('jobs-list-al');
  await page.getByRole('option', { name: alpha.name }).click();
  await expect(page.getByText('No jobs match these filters.')).toBeVisible();
  await page.getByRole('button', { name: 'Status: Failed. Change filter' }).click();
  await page.getByRole('menuitemradio', { name: 'All' }).click();
  await page.getByRole('button', { name: 'Job type: All. Change filter' }).click();
  await page.getByRole('menuitemradio', { name: 'Create project' }).click();
  await expect(page.getByRole('row')).toHaveCount(2);
  await expect(title).toBeVisible();
  await page.getByRole('button', { name: 'Job type: Create project. Change filter' }).click();
  await page.getByRole('menuitemradio', { name: 'All job types' }).click();

  // Search in the browser, and Clear filters.
  await page.getByRole('searchbox', { name: 'Search jobs' }).fill('zzz-no-such-job');
  await expect(page.getByText('No jobs match these filters.')).toBeVisible();
  await page.getByRole('button', { name: 'Clear filters' }).click();
  await expect(page.getByRole('combobox', { name: 'Project: All. Change filter' })).toBeVisible();
  await expect(title).toBeVisible();

  // Sort by when the job started.
  const started = page.getByRole('columnheader', { name: 'Started' });
  await expect(started).toHaveAttribute('aria-sort', 'descending');
  await started.getByRole('button').click();
  await expect(started).toHaveAttribute('aria-sort', 'ascending');
  await started.getByRole('button').click();

  // A job's page.
  await title.click();
  await expect(page).toHaveURL(`/jobs/${alpha.createJob.id}`);
  await expect(
    page.getByRole('heading', { level: 1, name: /^Create project “First version”/ }),
  ).toBeVisible();
  await expect(page.getByText('Succeeded')).toBeVisible();
  // The stand-in's lock writes nothing.
  await expect(page.getByText('This job wrote nothing to its log.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Copy' })).toBeDisabled();
  await page.getByRole('button', { name: 'View project' }).click();
  await expect(page).toHaveURL(`/projects/${alpha.id}`);

  // An install that wrote a log: search it and download it.
  const client = await nebi.api();
  const held = await heldInstall(client, alpha.id, alpha.dir);
  try {
    await page.goto(`/jobs/${held.job.id}`);
    await expect(page.getByRole('log', { name: 'Job log' })).toContainText('(step 3)');
    held.release();
    await expect(page.getByText('Succeeded', { exact: true })).toBeVisible();
  } finally {
    held.cleanUp();
  }
  await page.getByRole('searchbox', { name: 'Search logs' }).fill('numpy (step 2)');
  await expect(page.getByRole('status').filter({ hasText: /^1 matching line$/ })).toBeVisible();
  await expect(page.getByRole('log', { name: 'Job log' }).locator('mark')).toHaveCount(1);
  const download = page.getByRole('link', { name: 'Download' });
  await expect(download).toHaveAttribute('href', /\/api\/v1\/jobs\/[^/]+\/logs$/);
  const [file] = await Promise.all([page.waitForEvent('download'), download.click()]);
  expect(file.suggestedFilename()).toMatch(/^e2e-jobs-list-alpha-install-[0-9a-f]+\.log$/);
  const saved = await file.path();
  expect(readFileSync(saved, 'utf8')).toContain('downloading numpy (step 2)');

  // The filters last while the window is open.
  await page.getByRole('link', { name: 'Jobs', exact: true }).first().click();
  await page.getByRole('searchbox', { name: 'Search jobs' }).fill('create');
  await title.click();
  await page.getByRole('navigation', { name: 'breadcrumb' }).getByRole('link', { name: 'Jobs' }).click();
  await expect(page.getByRole('searchbox', { name: 'Search jobs' })).toHaveValue('create');
  // A reload clears them.
  await page.reload();
  await expect(page.getByRole('searchbox', { name: 'Search jobs' })).toHaveValue('');

  // A job this process does not have.
  await page.goto('/jobs/0f0f0f0f-0000-4000-8000-000000000000');
  await expect(page.getByRole('heading', { level: 1, name: 'Job not found' })).toBeVisible();
  await page.getByRole('link', { name: 'Back to Jobs' }).click();
  await expect(page).toHaveURL('/jobs');

  // The unknown job's 404 is the page's one error.
  expect(problems.filter((p) => !p.includes('404'))).toEqual([]);
});

test('a running job: the live log, Cancel job, and the cancelled job', async ({
  page,
  nebi,
}) => {
  const beta = await project(nebi, 'e2e-jobs-cancel');
  const client = await nebi.api();
  const held = await heldInstall(client, beta.id, beta.dir);
  try {
    await nebi.signIn(page);
    await openJobs(page);
    const row = page.getByRole('row').filter({
      has: page.getByRole('link', { name: beta.name, exact: true }),
    }).filter({ hasText: 'Install' });
    await expect(row.getByText('Running')).toBeVisible();

    await row.getByRole('link', { name: 'Install' }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'Install' })).toBeVisible();
    await expect(page.getByText('Running', { exact: true })).toBeVisible();
    await expect(page.getByText('Streaming: job in progress')).toBeVisible();
    const log = page.getByRole('log', { name: 'Job log' });
    // The log grows while the page is open: it is streamed.
    await expect(log).toContainText('(step 2)');
    await expect(log).toContainText('(step 6)');

    await page.getByRole('button', { name: 'Cancel job' }).click();
    await expect(page.getByText('Cancelled', { exact: true })).toBeVisible();
    const toasts = page.getByRole('region', { name: 'Notifications' });
    await expect(toasts.getByText('Job cancelled')).toBeVisible();
    await expect(
      toasts.getByText(`Install on ${beta.name}. Nothing changed.`),
    ).toBeVisible();
    await expect(page.getByRole('button', { name: 'View project' })).toBeEnabled();
    await expect(page.getByText('Streaming: job in progress')).toHaveCount(0);
    await expect(page.getByText('Ended').locator('..')).not.toContainText('–');

    await openJobs(page);
    await expect(row.getByText('Cancelled')).toBeVisible();
  } finally {
    held.cleanUp();
  }
  expect(problems).toEqual([]);
});

test('a job that ends while its page is open, and one that fails', async ({
  page,
  nebi,
}) => {
  const gamma = await project(nebi, 'e2e-jobs-ends');
  const client = await nebi.api();
  await nebi.signIn(page);

  let held = await heldInstall(client, gamma.id, gamma.dir);
  try {
    await page.goto(`/jobs/${held.job.id}`);
    await expect(page.getByRole('button', { name: 'Cancel job' })).toBeVisible();
    await expect(page.getByRole('log', { name: 'Job log' })).toContainText('(step 2)');
    held.release();
    await expect(page.getByText('Succeeded', { exact: true })).toBeVisible();
    await expect(page.getByRole('log', { name: 'Job log' })).toContainText(
      'linked every package',
    );
    await expect(page.getByRole('button', { name: 'View project' })).toBeVisible();
  } finally {
    held.cleanUp();
  }

  held = await heldInstall(client, gamma.id, gamma.dir);
  try {
    await page.goto(`/jobs/${held.job.id}`);
    await expect(page.getByRole('log', { name: 'Job log' })).toContainText('(step 2)');
    held.fail();
    await waitForStatus(client, held.job.id, /^failed$/);
    const banner = page.getByRole('alert').filter({ hasText: 'Job failed' });
    await expect(banner).toBeVisible();
    // No error code: the banner has the prototype's sentence, and the raw
    // message is at the end of the log, never in the banner.
    await expect(banner).toContainText(
      'This job couldn’t be completed successfully. Please see logs for details.',
    );
    await expect(banner).not.toContainText('pixi install');
    const log = page.getByRole('log', { name: 'Job log' });
    await expect(log).toContainText('connection closed before message completed');
    await expect(log).toContainText('[nebi] pixi install');
  } finally {
    held.cleanUp();
  }
  expect(problems).toEqual([]);
});

test('the Jobs pages pass axe in light and dark @a11y', async ({ page, nebi }) => {
  const delta = await project(nebi, 'e2e-jobs-a11y');
  const client = await nebi.api();
  const held = await heldInstall(client, delta.id, delta.dir);
  try {
    await nebi.signIn(page);
    for (const theme of ['light', 'dark'] as const) {
      await page.emulateMedia({ colorScheme: theme });
      await openJobs(page);
      await expectNoCriticalOrSeriousA11yViolations(page);
      await page.getByRole('combobox', { name: 'Project: All. Change filter' }).click();
      await expect(page.getByRole('listbox', { name: 'Projects' })).toBeVisible();
      await expectNoCriticalOrSeriousA11yViolations(page);
      await page.keyboard.press('Escape');
      await page.goto(`/jobs/${held.job.id}`);
      await expect(page.getByText('Streaming: job in progress')).toBeVisible();
      await expectNoCriticalOrSeriousA11yViolations(page);
      await page.goto(`/jobs/${delta.createJob.id}`);
      await expect(page.getByText('This job wrote nothing to its log.')).toBeVisible();
      await expectNoCriticalOrSeriousA11yViolations(page);
    }
  } finally {
    held.release();
    await waitForStatus(client, held.job.id, /^completed$/);
    held.cleanUp();
  }
  expect(problems).toEqual([]);
});
