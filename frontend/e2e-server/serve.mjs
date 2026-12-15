// Starts the nebi-server that `npm run test:e2e:server` built from the tree
// (.e2e/nebi-server, or NEBI_E2E_SERVER_BIN), on SQLite in a new temporary
// directory, with auth.type dummy and "admin" as the admin group.
// Playwright runs it as a web server: node e2e-server/serve.mjs <port>
// [base path].
import { spawn } from 'node:child_process';
import { existsSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const [port, basePath = ''] = process.argv.slice(2);
if (!port) {
  throw new Error('usage: node e2e-server/serve.mjs <port> [base path]');
}
// NEBI_E2E_SERVER_BIN runs another build instead, such as ./bin/nebi-server
// of `make build` for the parity screenshots.
const binary =
  process.env.NEBI_E2E_SERVER_BIN ||
  fileURLToPath(new URL('../.e2e/nebi-server', import.meta.url));
if (!existsSync(binary)) {
  throw new Error(
    `${binary} is missing: run npm run test:e2e:server, which builds it`,
  );
}

const dir = mkdtempSync(join(tmpdir(), 'nebi-e2e-server-'));
writeFileSync(
  join(dir, 'config.yaml'),
  [
    'server:',
    '  host: 127.0.0.1',
    `  port: ${Number(port)}`,
    `  base_path: ${JSON.stringify(basePath)}`,
    'database:',
    '  driver: sqlite',
    `  dsn: ${JSON.stringify(join(dir, 'nebi.db'))}`,
    'auth:',
    '  type: dummy',
    '  oidc_admin_groups: admin',
    'log:',
    '  level: warn',
    '',
  ].join('\n'),
);

const server = spawn(binary, [], { cwd: dir, stdio: 'inherit' });
const stop = () => server.kill('SIGTERM');
process.on('SIGINT', stop);
process.on('SIGTERM', stop);
server.on('exit', (code) => {
  rmSync(dir, { recursive: true, force: true });
  process.exit(code ?? 0);
});
