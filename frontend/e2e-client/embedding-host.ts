// What embedding.spec.ts runs besides the suite's own nebi-web
// (https://github.com/nebari-dev/nebi/issues/746 part 2): a second
// nebi-web with a base path and allowed origins, the host that frames it,
// and a page of an origin that is not allowed.
//
//   - nebi-web on 127.0.0.1:EMBED_WEB_PORT, --base-path /nebi, allowed
//     origins HOST_ORIGIN and https://hub.example.com, on a data directory
//     of its own, with the suite's stand-in pixi.
//   - The host, on HOST_ORIGIN (http://localhost:EMBED_HOST_PORT): one
//     server that serves the host page and is the host's reverse proxy, as
//     JupyterLab is with jupyter-server-proxy. Every request under /nebi is
//     forwarded to nebi-web with "Authorization: Bearer <token>" added, the
//     token read from nebi-web's owner.json for each request (assumptions
//     13 and 23), and every other header as the browser sent it, Host and
//     Origin included (assumption 17). It records each request it forwards,
//     and whether the token was anywhere in the response.
//   - The other page, on OTHER_ORIGIN (http://127.0.0.1:EMBED_OTHER_PORT):
//     a site that is not allowed, which tries to frame the UI.
//
// The three ports come from NEBI_E2E_EMBED_WEB_PORT,
// NEBI_E2E_EMBED_HOST_PORT and NEBI_E2E_EMBED_OTHER_PORT, by default
// 18485, 18486 and 18487, next to the suite's own nebi-web (18480).
//
// This stand-in is not jupyter-server-proxy: it forwards headers and
// streams responses the way assumption 17 asks a proxy to, so it proves
// what nebi-web and the app do behind such a proxy, not that
// jupyter-server-proxy behaves like it (assumption 25).
import { type ChildProcess, spawn } from 'node:child_process';
import { existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import http from 'node:http';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const frontend = fileURLToPath(new URL('..', import.meta.url));
const exe = process.platform === 'win32' ? '.exe' : '';

export const BASE_PATH = '/nebi';
export const EMBED_WEB_PORT = Number(process.env.NEBI_E2E_EMBED_WEB_PORT || 18485);
export const EMBED_HOST_PORT = Number(process.env.NEBI_E2E_EMBED_HOST_PORT || 18486);
export const EMBED_OTHER_PORT = Number(process.env.NEBI_E2E_EMBED_OTHER_PORT || 18487);

/** The origin of the host page and its proxy: allowed. */
export const HOST_ORIGIN = `http://localhost:${EMBED_HOST_PORT}`;
/** A second allowed origin, never served: messages to it reach no page here. */
export const NAMED_ORIGIN = 'https://hub.example.com';
/** The origin of a site that is not allowed. */
export const OTHER_ORIGIN = `http://127.0.0.1:${EMBED_OTHER_PORT}`;
/** nebi-web's own origin, on loopback. */
export const WEB_ORIGIN = `http://127.0.0.1:${EMBED_WEB_PORT}`;

/** One request the proxy forwarded. */
export interface Forwarded {
  method: string;
  path: string;
  origin?: string;
  secFetchSite?: string;
  status: number;
  /** Whether the session token was in the response's headers or body. */
  leakedToken: boolean;
}

export interface Embedded {
  /** nebi-web's data directory. */
  dataDir: string;
  /** The sign-in URL nebi-web printed. */
  signInUrl: string;
  /** What the proxy forwarded, in order. */
  forwarded: Forwarded[];
  /** The session token, as the proxy reads it. */
  token: () => string;
  /** Stops everything and removes the directories. */
  stop: () => Promise<void>;
}

function binary(name: string): string {
  const file = path.join(frontend, '.e2e', `${name}${exe}`);
  if (!existsSync(file)) {
    throw new Error(`${file} is missing: run npm run test:e2e:client, which builds it`);
  }
  return file;
}

async function startNebiWeb(root: string, dataDir: string) {
  const child: ChildProcess = spawn(
    binary('nebi-web'),
    [
      '--port',
      String(EMBED_WEB_PORT),
      '--base-path',
      BASE_PATH,
      '--allowed-origin',
      HOST_ORIGIN,
      '--allowed-origin',
      NAMED_ORIGIN,
    ],
    {
      env: {
        ...process.env,
        NEBI_DATA_DIR: dataDir,
        NEBI_PROJECTS_DIR: path.join(root, 'projects'),
        NEBI_PIXI_PATH: binary('fakepixi'),
        NEBI_SECRETS_KEY: 'e2e-client-secrets-key-0123456789abcdef',
      },
      stdio: ['ignore', 'pipe', 'inherit'],
    },
  );
  let out = '';
  child.stdout?.on('data', (chunk: Buffer) => {
    out += chunk.toString();
  });
  const deadline = Date.now() + 30_000;
  for (;;) {
    const url = out.match(/(http:\/\/127\.0\.0\.1:\d+\/nebi\/\?token=\S+)/)?.[1];
    if (url) {
      child.stdout?.removeAllListeners('data');
      child.stdout?.resume();
      return { child, signInUrl: url };
    }
    if (child.exitCode !== null || Date.now() > deadline) {
      child.kill('SIGTERM');
      throw new Error(`nebi-web under ${BASE_PATH} did not start:\n${out}`);
    }
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
}

function hostPage(): string {
  // The host page: it frames the path in ?src= (the projects list by
  // default), keeps every message it receives with its origin and whether
  // the frame sent it, and calls the client API through its own proxy as
  // a host such as jupyterlab-launchpad does (assumption 21).
  return `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>Host</title></head>
<body style="margin:0">
<iframe id="nebi" title="Nebi" style="border:0;width:1400px;height:860px"></iframe>
<script>
  window.received = [];
  const frame = document.getElementById('nebi');
  window.addEventListener('message', (event) => {
    window.received.push({
      origin: event.origin,
      data: event.data,
      fromFrame: event.source === frame.contentWindow,
    });
  });
  window.callNebi = async (method, path, body) => {
    const response = await fetch('${BASE_PATH}/api/v1' + path, {
      method,
      headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    return { status: response.status, body: await response.json() };
  };
  frame.src = new URLSearchParams(location.search).get('src') || '${BASE_PATH}/projects';
</script>
</body>
</html>`;
}

function otherPage(): string {
  // A page of a site that is not allowed: it frames ?src=, and tries to
  // call the API as any page can, without reading the answer.
  return `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>Other</title></head>
<body style="margin:0">
<iframe id="nebi" title="Nebi" style="border:0;width:1200px;height:700px"></iframe>
<script>
  window.attempt = (url, method, body) =>
    fetch(url, { method, mode: 'no-cors', credentials: 'include', body })
      .then(() => 'sent', (error) => String(error));
  const src = new URLSearchParams(location.search).get('src');
  if (src) document.getElementById('nebi').src = src;
</script>
</body>
</html>`;
}

function send(res: http.ServerResponse, type: string, body: string) {
  res.writeHead(200, { 'Content-Type': type, 'Cache-Control': 'no-store' });
  res.end(body);
}

/** Listens on both loopback addresses a browser may use for localhost. */
async function listenOnLoopback(
  handler: http.RequestListener,
  port: number,
  hosts: string[],
): Promise<http.Server[]> {
  const servers: http.Server[] = [];
  for (const host of hosts) {
    const server = http.createServer(handler);
    const ok = await new Promise<boolean>((resolve, reject) => {
      server.once('error', (error: NodeJS.ErrnoException) => {
        // A machine without IPv6 has no ::1.
        if (host === '::1' && error.code === 'EADDRNOTAVAIL') resolve(false);
        else reject(error);
      });
      server.listen(port, host, () => resolve(true));
    });
    if (ok) servers.push(server);
  }
  return servers;
}

/** Starts nebi-web under the base path, the host and the other page. */
export async function startEmbedded(): Promise<Embedded> {
  const root = mkdtempSync(path.join(tmpdir(), 'nebi-e2e-embed-'));
  const dataDir = path.join(root, 'data');
  const web = await startNebiWeb(root, dataDir);
  const token = () =>
    (JSON.parse(readFileSync(path.join(dataDir, 'owner.json'), 'utf8')) as { token: string })
      .token;
  const forwarded: Forwarded[] = [];

  const proxy: http.RequestListener = (req, res) => {
    const url = req.url ?? '/';
    if (url === '/host.html' || url.startsWith('/host.html?')) {
      send(res, 'text/html; charset=utf-8', hostPage());
      return;
    }
    if (url !== BASE_PATH && !url.startsWith(`${BASE_PATH}/`) && !url.startsWith(`${BASE_PATH}?`)) {
      res.writeHead(404, { 'Content-Type': 'text/plain' });
      res.end('not served by the host');
      return;
    }
    const secret = token();
    const headers = { ...req.headers, authorization: `Bearer ${secret}` };
    const upstream = http.request(
      { host: '127.0.0.1', port: EMBED_WEB_PORT, method: req.method, path: url, headers },
      (answer) => {
        const record: Forwarded = {
          method: req.method ?? 'GET',
          path: url,
          origin: req.headers.origin,
          secFetchSite: req.headers['sec-fetch-site'] as string | undefined,
          status: answer.statusCode ?? 0,
          leakedToken: JSON.stringify(answer.headers).includes(secret),
        };
        forwarded.push(record);
        res.writeHead(answer.statusCode ?? 502, answer.headers);
        // Streams the answer as it comes (the log stream is server-sent
        // events), looking for the token across chunk boundaries.
        let tail = '';
        answer.on('data', (chunk: Buffer) => {
          const text = tail + chunk.toString('latin1');
          if (text.includes(secret)) record.leakedToken = true;
          tail = text.slice(-secret.length);
          res.write(chunk);
        });
        answer.on('end', () => res.end());
      },
    );
    upstream.on('error', () => {
      if (!res.headersSent) res.writeHead(502);
      res.end();
    });
    req.pipe(upstream);
  };
  const other: http.RequestListener = (req, res) => {
    if (req.url?.startsWith('/other.html')) {
      send(res, 'text/html; charset=utf-8', otherPage());
      return;
    }
    res.writeHead(404);
    res.end();
  };

  const servers = [
    ...(await listenOnLoopback(proxy, EMBED_HOST_PORT, ['127.0.0.1', '::1'])),
    ...(await listenOnLoopback(other, EMBED_OTHER_PORT, ['127.0.0.1'])),
  ];

  return {
    dataDir,
    signInUrl: web.signInUrl,
    forwarded,
    token,
    stop: async () => {
      for (const server of servers) {
        server.closeAllConnections();
        await new Promise((resolve) => server.close(resolve));
      }
      if (web.child.exitCode === null) {
        const exited = new Promise((resolve) => web.child.once('exit', resolve));
        web.child.kill('SIGTERM');
        await exited;
      }
      rmSync(root, { recursive: true, force: true });
    },
  };
}

/**
 * Sends one request as a program would, with the headers given and no
 * others, and returns its status and body: for the Host and Origin rules,
 * which a browser does not let a page set.
 */
export function rawRequest(
  port: number,
  method: string,
  requestPath: string,
  headers: Record<string, string>,
): Promise<{ status: number; body: string; headers: http.IncomingHttpHeaders }> {
  return new Promise((resolve, reject) => {
    const req = http.request(
      { host: '127.0.0.1', port, method, path: requestPath, headers },
      (res) => {
        let body = '';
        res.on('data', (chunk: Buffer) => {
          body += chunk.toString();
        });
        res.on('end', () =>
          resolve({ status: res.statusCode ?? 0, body, headers: res.headers }),
        );
      },
    );
    req.on('error', reject);
    req.end();
  });
}
