// Builds what the client app's end-to-end tests run, from the tree:
//
//   - the client app, copied into nebi-web's embed (dist/client and
//     internal/frontend/clientapp/dist);
//   - .e2e/nebi-web, the real local web app;
//   - .e2e/fakepixi, the stand-in for pixi (fakepixi/), at pixi's
//     minimum version: the nebi binary tests' stand-in, with an install a
//     test can hold running;
//   - .e2e/teamserver, a real team server in-process (teamserver/).
//
// npm run test:e2e:client runs this, then Playwright.
import { execFileSync } from 'node:child_process';
import { mkdirSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const frontend = fileURLToPath(new URL('..', import.meta.url));
const repo = fileURLToPath(new URL('../..', import.meta.url));
const exe = process.platform === 'win32' ? '.exe' : '';

const run = (command, args, cwd) =>
  execFileSync(command, args, { cwd, stdio: 'inherit' });

const pixiVersion = readFileSync(`${repo}/internal/pixi/version.go`, 'utf8').match(
  /MinimumVersion\s*=\s*"([^"]+)"/,
)?.[1];
if (!pixiVersion) throw new Error('internal/pixi/version.go has no MinimumVersion');

mkdirSync(`${frontend}/.e2e`, { recursive: true });
run('npm', ['run', 'build', '--workspace', '@nebi/client'], frontend);
run('node', ['scripts/copy-dist.mjs', 'client'], frontend);
run('go', ['build', '-o', `frontend/.e2e/nebi-web${exe}`, './cmd/nebi-web'], repo);
run(
  'go',
  [
    'build',
    '-ldflags',
    `-X main.version=${pixiVersion}`,
    '-o',
    `frontend/.e2e/fakepixi${exe}`,
    './frontend/e2e-client/fakepixi',
  ],
  repo,
);
run(
  'go',
  [
    'test',
    '-c',
    '-tags',
    'e2e',
    '-o',
    `frontend/.e2e/teamserver${exe}`,
    './frontend/e2e-client/teamserver',
  ],
  repo,
);
