import { defineConfig, devices } from '@playwright/test';

// The server UI against a real nebi-server built from the tree, with
// auth.type dummy: `npm run test:e2e:server` builds the app and the binary,
// then runs this. One server at the root and one under server.base_path.
const port = Number(process.env.NEBI_E2E_SERVER_PORT || 18470);
const basePathPort = port + 1;
const basePath = '/nebi';

export default defineConfig({
  testDir: './e2e-server',
  outputDir: './test-results/server',
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  workers: 1,
  reporter: [['list']],
  use: { trace: 'on-first-retry' },
  webServer: [
    {
      command: `node e2e-server/serve.mjs ${port}`,
      url: `http://127.0.0.1:${port}/api/v1/health`,
      reuseExistingServer: false,
    },
    {
      command: `node e2e-server/serve.mjs ${basePathPort} ${basePath}`,
      url: `http://127.0.0.1:${basePathPort}${basePath}/api/v1/health`,
      reuseExistingServer: false,
    },
  ],
  projects: [
    {
      name: 'root',
      use: {
        ...devices['Desktop Chrome'],
        baseURL: `http://127.0.0.1:${port}`,
      },
    },
    {
      name: 'base-path',
      use: {
        ...devices['Desktop Chrome'],
        baseURL: `http://127.0.0.1:${basePathPort}${basePath}/`,
      },
    },
  ],
});
