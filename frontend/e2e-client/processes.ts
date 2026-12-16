// Starting and stopping the processes of the client app's end-to-end
// tests: the team server and nebi-web, built by build.mjs. The global
// setup starts both; a test that restarts nebi-web (to end the page's
// session) does it with restartNebiWeb(). Their state (pids, URLs,
// directories) is kept in .e2e/client-state.json, which the setup, the
// tests' workers and the teardown share.
import { type ChildProcess, spawn } from 'node:child_process';
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const frontend = fileURLToPath(new URL('..', import.meta.url));
const e2eDir = path.join(frontend, '.e2e');
const exe = process.platform === 'win32' ? '.exe' : '';
const stateFile = path.join(e2eDir, 'client-state.json');

export const NEBI_WEB_PORT = Number(process.env.NEBI_E2E_CLIENT_PORT || 18480);

/** What the setup started, as the tests read it. */
export interface E2EState {
  /** The temporary directory holding the data and projects directories. */
  root: string;
  dataDir: string;
  /** nebi-web's origin: http://127.0.0.1:<port>. */
  origin: string;
  /** The one-time sign-in URL nebi-web printed last. */
  signInUrl: string;
  /** The team server's URL, to connect to. */
  teamServerUrl: string;
  pids: { nebiWeb: number; teamServer: number };
}

export function readState(): E2EState {
  return JSON.parse(readFileSync(stateFile, 'utf8')) as E2EState;
}

function writeState(state: E2EState): void {
  writeFileSync(stateFile, JSON.stringify(state, null, 2));
}

function binary(name: string): string {
  const file = path.join(e2eDir, `${name}${exe}`);
  if (!existsSync(file)) {
    throw new Error(`${file} is missing: run npm run test:e2e:client, which builds it`);
  }
  return file;
}

async function until<T>(
  what: string,
  read: () => T | undefined,
  timeoutMs = 30_000,
): Promise<T> {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const value = read();
    if (value !== undefined) return value;
    if (Date.now() > deadline) throw new Error(`timed out waiting for ${what}`);
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
}

/** Starts the team server and waits for its URL. */
async function startTeamServer(root: string): Promise<{ pid: number; url: string }> {
  const urlFile = path.join(root, 'teamserver.url');
  const child = spawn(
    binary('teamserver'),
    ['-test.run', '^TestTeamServer$', '-test.timeout', '0'],
    {
      env: { ...process.env, NEBI_E2E_TEAMSERVER_URL_FILE: urlFile },
      stdio: ['ignore', 'ignore', 'inherit'],
      detached: true,
    },
  );
  child.unref();
  const url = await until('the team server', () =>
    existsSync(urlFile) ? readFileSync(urlFile, 'utf8') : undefined,
  );
  return { pid: child.pid as number, url };
}

/** Starts nebi-web on the data directory and reads its sign-in URL. */
async function startNebiWeb(
  root: string,
  dataDir: string,
): Promise<{ pid: number; signInUrl: string }> {
  const child: ChildProcess = spawn(
    binary('nebi-web'),
    ['--port', String(NEBI_WEB_PORT)],
    {
      env: {
        ...process.env,
        NEBI_DATA_DIR: dataDir,
        NEBI_PROJECTS_DIR: path.join(root, 'projects'),
        NEBI_PIXI_PATH: binary('fakepixi'),
        // Keeps secrets in an encrypted file, off the OS keyring.
        NEBI_SECRETS_KEY: 'e2e-client-secrets-key-0123456789abcdef',
      },
      stdio: ['ignore', 'pipe', 'inherit'],
      detached: true,
    },
  );
  let out = '';
  child.stdout?.on('data', (chunk: Buffer) => {
    out += chunk.toString();
  });
  const signInUrl = await until('nebi-web’s sign-in URL', () =>
    out.match(/(http:\/\/127\.0\.0\.1:\d+\S*\?token=\S+)/)?.[1],
  );
  child.stdout?.removeAllListeners('data');
  child.stdout?.resume();
  child.unref();
  return { pid: child.pid as number, signInUrl };
}

function kill(pid: number): void {
  try {
    process.kill(pid, 'SIGTERM');
  } catch {
    // Already gone.
  }
}

async function gone(pid: number): Promise<void> {
  await until(`process ${pid} to stop`, () => {
    try {
      process.kill(pid, 0);
      return undefined;
    } catch {
      return true;
    }
  });
}

/** Starts everything, on new empty directories. */
export async function startAll(): Promise<E2EState> {
  mkdirSync(e2eDir, { recursive: true });
  const root = mkdtempSync(path.join(tmpdir(), 'nebi-e2e-client-'));
  const dataDir = path.join(root, 'data');
  const teamServer = await startTeamServer(root);
  const nebiWeb = await startNebiWeb(root, dataDir);
  const state: E2EState = {
    root,
    dataDir,
    origin: `http://127.0.0.1:${NEBI_WEB_PORT}`,
    signInUrl: nebiWeb.signInUrl,
    teamServerUrl: teamServer.url,
    pids: { nebiWeb: nebiWeb.pid, teamServer: teamServer.pid },
  };
  writeState(state);
  return state;
}

/** Stops everything and removes the directories. */
export async function stopAll(): Promise<void> {
  if (!existsSync(stateFile)) return;
  const state = readState();
  kill(state.pids.nebiWeb);
  kill(state.pids.teamServer);
  await gone(state.pids.nebiWeb);
  await gone(state.pids.teamServer);
  rmSync(state.root, { recursive: true, force: true });
  rmSync(stateFile, { force: true });
}

/**
 * Restarts nebi-web on the same data directory and port: it gets a new
 * session token, so a page signed in before has its session ended.
 * Returns the new sign-in URL.
 */
export async function restartNebiWeb(): Promise<string> {
  const state = readState();
  kill(state.pids.nebiWeb);
  await gone(state.pids.nebiWeb);
  const nebiWeb = await startNebiWeb(state.root, state.dataDir);
  writeState({
    ...state,
    signInUrl: nebiWeb.signInUrl,
    pids: { ...state.pids, nebiWeb: nebiWeb.pid },
  });
  return nebiWeb.signInUrl;
}
