// The fixtures and helpers of the client app's end-to-end tests. Every
// test of e2e-client imports test and expect from here, never from
// @playwright/test, and gets `nebi`:
//
//   test('…', async ({ page, nebi }) => {
//     await nebi.signIn(page);                       // the one-time URL
//     const { project, job } = await nebi.createProject('demo');
//     await nebi.waitForJob(job.id);                 // until it ends
//     await nebi.connectToTeamServer('jordan.lee');  // a dummy user
//     await nebi.restart();                          // ends the page's session
//   });
//
// The API helpers call the client API as the CLI does, with nebi-web's
// session token from owner.json in its data directory; the page never
// sees that token. The global setup (global-setup.ts) starts nebi-web on
// an empty data directory with a stand-in for pixi, and the team server.
import { readFileSync } from 'node:fs';
import path from 'node:path';
import {
  type APIRequestContext,
  test as base,
  expect,
  type Page,
  request,
} from '@playwright/test';
import { type E2EState, readState, restartNebiWeb } from './processes';

interface Job {
  id: string;
  status: string;
  type: string;
  error_code?: string;
}

export interface Nebi {
  /** What the setup started: URLs, directories. */
  state: E2EState;
  /**
   * Opens nebi-web's one-time sign-in URL: the page lands on /projects.
   * Every page tour counts as seen, so no tour prompt covers a page, unless
   * the spec is about the tours ({ tours: true }).
   */
  signIn: (page: Page, options?: { tours?: boolean }) => Promise<void>;
  /** POST /projects with a small spec; returns the project and its create job. */
  createProject: (
    name: string,
  ) => Promise<{ project: { id: string; name: string }; job: Job }>;
  /** Polls GET /jobs/{id} until the job ends; fails unless it completed. */
  waitForJob: (id: string) => Promise<Job>;
  /** POST /server/connect to the team server as a dummy user. */
  connectToTeamServer: (username: string, groups?: string[]) => Promise<void>;
  /** Restarts nebi-web: the session of every open page ends. */
  restart: () => Promise<void>;
  /** A client of the client API, with the session token. */
  api: () => Promise<APIRequestContext>;
}

function sessionToken(dataDir: string): string {
  const owner = JSON.parse(
    readFileSync(path.join(dataDir, 'owner.json'), 'utf8'),
  ) as { token: string };
  return owner.token;
}

export const test = base.extend<{ nebi: Nebi }>({
  nebi: async ({ playwright: _ }, use) => {
    const contexts: APIRequestContext[] = [];
    const api = async () => {
      const state = readState();
      const context = await request.newContext({
        baseURL: `${state.origin}/api/v1/`,
        extraHTTPHeaders: {
          Authorization: `Bearer ${sessionToken(state.dataDir)}`,
        },
      });
      contexts.push(context);
      return context;
    };
    const ok = async <T>(response: Awaited<ReturnType<APIRequestContext['get']>>) => {
      expect(response.ok(), await response.text()).toBe(true);
      return (await response.json()) as T;
    };
    const nebi: Nebi = {
      get state() {
        return readState();
      },
      api,
      signIn: async (page, options = {}) => {
        await page.goto(readState().signInUrl);
        await expect(page).toHaveURL(/\/projects$/);
        if (!options.tours) {
          // TOUR_SEEN_KEY of apps/client/src/lib/preferences.ts.
          await page.evaluate(() =>
            window.localStorage.setItem('nebi:tourSeen', 'project'),
          );
        }
      },
      createProject: async (name) => {
        const client = await api();
        return ok(
          await client.post('projects', {
            data: {
              name,
              description: 'First version',
              spec: {
                platforms: ['linux-64', 'osx-arm64'],
                channels: ['conda-forge'],
                packages: [{ name: 'python', operator: '>=', constraint: '3.11' }],
              },
            },
          }),
        );
      },
      waitForJob: async (id) => {
        const client = await api();
        let job: Job | undefined;
        await expect
          .poll(
            async () => {
              job = await ok<Job>(await client.get(`jobs/${id}`));
              return job.status;
            },
            { timeout: 30_000 },
          )
          .toMatch(/^(completed|failed|cancelled)$/);
        expect(job?.status, JSON.stringify(job)).toBe('completed');
        return job as Job;
      },
      connectToTeamServer: async (username, groups = []) => {
        const client = await api();
        await ok(
          await client.post('server/connect', {
            data: { url: readState().teamServerUrl, username, groups },
          }),
        );
      },
      restart: async () => {
        await restartNebiWeb();
      },
    };
    await use(nebi);
    for (const context of contexts) await context.dispose();
  },
});

export { expect };
