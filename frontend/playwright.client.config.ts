import { defineConfig, devices } from '@playwright/test';
import { NEBI_WEB_PORT } from './e2e-client/processes';

// The client app against a real nebi-web built from the tree, on an empty
// data directory, with a stand-in for pixi and a real team server:
// `npm run test:e2e:client` builds them (e2e-client/build.mjs), then runs
// this. The global setup starts the processes; the tests share them and
// one restarts nebi-web, so they run one at a time.
export default defineConfig({
  testDir: './e2e-client',
  outputDir: './test-results/client',
  globalSetup: './e2e-client/global-setup.ts',
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: 0,
  workers: 1,
  reporter: [['list']],
  use: {
    baseURL: `http://127.0.0.1:${NEBI_WEB_PORT}`,
    trace: 'retain-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
});
