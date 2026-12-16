import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { Job } from '@/api/types';
import { connectedHandlers } from '@/pages/server/testData';
import { api, refusal, renderApp } from '@/test/render';
import { defaultImportName } from './format';

const slow = { timeout: 4000 };

const region = () => screen.getByRole('region', { name: 'Notifications' });

/** The Server page with the sample list, and the import calls recorded. */
function importHandlers(
  answer: () => Response = () =>
    HttpResponse.json(
      {
        project: { id: 'local-ml', name: 'ml-baseline', state: 'creating' },
        job: {
          id: 'job-import',
          type: 'server_import',
          status: 'running',
          project_id: 'local-ml',
          project_name: 'ml-baseline',
        },
      },
      { status: 202 },
    ) as Response,
) {
  const calls = { checks: [] as string[], imports: [] as unknown[] };
  let job: Job = {
    id: 'job-import',
    type: 'server_import',
    status: 'running',
    project_id: 'local-ml',
    project_name: 'ml-baseline',
  };
  const handlers = [
    http.get(api('/projects/validate-name'), ({ request }) => {
      const name = new URL(request.url).searchParams.get('name') ?? '';
      if (name.includes('/')) return refusal(422, 'invalid_name');
      if (name === 'taken-on-disk') return refusal(409, 'name_taken');
      return HttpResponse.json({ name });
    }),
    http.get(api('/projects/default-path'), ({ request }) =>
      HttpResponse.json({
        path: `/home/sam/nebi/${new URL(request.url).searchParams.get('name')}`,
      }),
    ),
    http.get(api('/server/projects/:id'), ({ params }) => {
      calls.checks.push(String(params.id));
      if (params.id === 'sp-jatic') {
        return refusal(404, 'server_project_not_found');
      }
      return HttpResponse.json({ id: params.id });
    }),
    http.post(api('/projects/import-from-server'), async ({ request }) => {
      const body = (await request.json()) as { install?: boolean };
      calls.imports.push(body);
      // The job says whether it installs, as the request asked.
      job = { ...job, install: !!body.install };
      return answer();
    }),
    http.get(api('/jobs/job-import'), () => HttpResponse.json(job)),
    ...connectedHandlers(),
  ];
  return {
    calls,
    handlers,
    finish: () => {
      job = { ...job, status: 'completed' };
    },
  };
}

async function openImport(
  handlers: Parameters<typeof renderApp>[1],
  row = 'ml-baseline',
) {
  const rendered = renderApp('/server', handlers);
  await screen.findByRole('cell', { name: 'jatic-cosmos' });
  await rendered.user.click(
    within(screen.getByRole('group', { name: `Actions for ${row}` })).getByRole(
      'button',
      { name: 'Import and install' },
    ),
  );
  const dialog = await screen.findByRole('dialog', {
    name: 'Import and install this project?',
  });
  return { ...rendered, dialog };
}

describe('defaultImportName', () => {
  const taken = (names: string[]) => (name: string) => names.includes(name);
  it('offers the server’s name when it is free', () => {
    expect(defaultImportName('ml', 'import', taken([]))).toBe('ml');
  });
  it('offers the first free name-N when it is taken, or for a copy', () => {
    expect(defaultImportName('ml', 'import', taken(['ml']))).toBe('ml-2');
    expect(defaultImportName('ml', 'copy', taken(['ml', 'ml-2']))).toBe('ml-3');
  });
});

describe('Import a server project', () => {
  it('imports and installs with the name and the path, and the toasts follow the job', async () => {
    const { calls, handlers, finish } = importHandlers();
    const { user, dialog } = await openImport(handlers);
    expect(dialog).toHaveTextContent(
      'Enter a name for the project on this machine.',
    );
    const name = within(dialog).getByLabelText('Project name');
    expect(name).toHaveValue('ml-baseline');
    expect(name).toHaveFocus();
    const path = within(dialog).getByLabelText('Path (optional)');
    await waitFor(() =>
      expect(path).toHaveAttribute(
        'placeholder',
        'e.g., /home/sam/nebi/ml-baseline',
      ),
    );
    expect(path).toHaveAccessibleDescription(
      'Where the project folder is created. Leave blank to use Nebi’s default location.',
    );
    // No folder picker in a browser.
    expect(
      within(dialog).queryByRole('button', { name: 'Choose a folder' }),
    ).not.toBeInTheDocument();
    await user.type(path, '/data/ml');
    await user.click(
      within(dialog).getByRole('button', { name: 'Import and install' }),
    );
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', {
          name: 'Import and install this project?',
        }),
      ).not.toBeInTheDocument(),
    );
    expect(calls.checks).toEqual(['sp-ml']);
    expect(calls.imports).toEqual([
      {
        server_project_id: 'sp-ml',
        name: 'ml-baseline',
        path: '/data/ml',
        install: true,
      },
    ]);
    expect(
      await within(region()).findByText('Importing ml-baseline…'),
    ).toBeInTheDocument();
    finish();
    expect(
      await within(region()).findByText(
        'ml-baseline imported and installed',
        {},
        slow,
      ),
    ).toBeInTheDocument();
  });

  it('imports without installing from the menu, with no path', async () => {
    const { calls, handlers } = importHandlers();
    const { user } = renderApp('/server', handlers);
    await screen.findByRole('cell', { name: 'jatic-cosmos' });
    await user.click(
      screen.getByRole('button', { name: 'More actions for ml-baseline' }),
    );
    await user.click(await screen.findByRole('menuitem', { name: 'Import' }));
    const dialog = await screen.findByRole('dialog', {
      name: 'Import this project?',
    });
    await user.click(within(dialog).getByRole('button', { name: 'Import' }));
    await waitFor(() => expect(calls.imports).toHaveLength(1));
    expect(calls.imports[0]).toEqual({
      server_project_id: 'sp-ml',
      name: 'ml-baseline',
      install: false,
    });
  });

  it('refuses an empty name and a name taken on this machine', async () => {
    const { calls, handlers } = importHandlers();
    const { user, dialog } = await openImport(handlers);
    const name = within(dialog).getByLabelText('Project name');
    const submit = within(dialog).getByRole('button', {
      name: 'Import and install',
    });
    await user.clear(name);
    expect(within(dialog).getByText('Enter a name.')).toBeVisible();
    expect(name).toHaveAttribute('aria-invalid', 'true');
    expect(submit).toBeDisabled();
    // Taken here, ignoring case.
    await user.type(name, 'SANDBOX');
    expect(
      within(dialog).getByText('A project with this name already exists.'),
    ).toBeVisible();
    expect(submit).toBeDisabled();
    // Taken on disk: the API says so.
    await user.clear(name);
    await user.type(name, 'taken-on-disk');
    expect(
      await within(dialog).findByText(
        'A project with this name already exists.',
      ),
    ).toBeVisible();
    expect(calls.imports).toEqual([]);
  });

  it('says why a name is not allowed', async () => {
    const { handlers } = importHandlers();
    const { user, dialog } = await openImport(handlers);
    const name = within(dialog).getByLabelText('Project name');
    await user.clear(name);
    await user.type(name, 'a/b');
    await waitFor(() => expect(name).toHaveAttribute('aria-invalid', 'true'));
    expect(name).not.toHaveAccessibleDescription('');
  });

  it.each([
    ['path_not_empty', 409],
    ['protected_path', 422],
    ['path_taken', 409],
  ])('shows %s at the path', async (code, status) => {
    const { handlers } = importHandlers(
      () => refusal(status, code) as Response,
    );
    const { user, dialog } = await openImport(handlers);
    const path = within(dialog).getByLabelText('Path (optional)');
    await user.type(path, '/etc');
    await user.click(
      within(dialog).getByRole('button', { name: 'Import and install' }),
    );
    await waitFor(() => expect(path).toHaveAttribute('aria-invalid', 'true'));
    expect(path).not.toHaveAccessibleDescription(
      'Where the project folder is created. Leave blank to use Nebi’s default location.',
    );
    expect(
      screen.getByRole('dialog', { name: 'Import and install this project?' }),
    ).toBeInTheDocument();
  });

  it('reports a project the server no longer has before importing', async () => {
    const { calls, handlers } = importHandlers();
    const { user, dialog } = await openImport(handlers, 'jatic-cosmos');
    await user.click(
      within(dialog).getByRole('button', { name: 'Import and install' }),
    );
    expect(
      await within(dialog).findByText('Couldn’t import jatic-cosmos'),
    ).toBeInTheDocument();
    expect(calls.checks).toEqual(['sp-jatic']);
    expect(calls.imports).toEqual([]);
  });

  it('offers a free name for another copy', async () => {
    const { handlers } = importHandlers();
    const { user } = renderApp('/server', handlers);
    await screen.findByRole('cell', { name: 'jatic-cosmos' });
    await user.click(
      screen.getByRole('button', { name: 'More actions for Project_1' }),
    );
    await user.click(
      await screen.findByRole('menuitem', { name: 'Import another copy' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Import another copy of this project?',
    });
    expect(dialog).toHaveTextContent(
      'Project_1 is already on this machine. Enter a name for the new copy. Both copies stay linked to the same project on the server.',
    );
    expect(within(dialog).getByLabelText('Project name')).toHaveValue(
      'Project_1-2',
    );
  });

  it('offers a folder picker on the desktop app', async () => {
    const { handlers } = importHandlers();
    const { user } = await openImport([
      http.get(api('/capabilities'), () =>
        HttpResponse.json({ folder_picker: true, save_file: true }),
      ),
      http.post(api('/desktop/pick-folder'), () =>
        HttpResponse.json({ path: '/Users/sam/work' }),
      ),
      ...handlers,
    ]);
    const dialog = screen.getByRole('dialog', {
      name: 'Import and install this project?',
    });
    await user.click(
      await within(dialog).findByRole('button', { name: 'Choose a folder' }),
    );
    await waitFor(() =>
      expect(within(dialog).getByLabelText('Path (optional)')).toHaveValue(
        '/Users/sam/work',
      ),
    );
  });
});
