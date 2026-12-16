import { cpSync, existsSync, rmSync } from 'node:fs';

// Go embeds each app in its own package, so a binary carries only the app it
// serves: internal/frontend/clientapp for nebi-web and the desktop app,
// internal/frontend/serverapp for nebi-server. Replace each copy after every
// successful build so a binary cannot embed assets from an earlier build.
//
// Usage: node scripts/copy-dist.mjs [client] [server] (both by default).
const targets = {
  client: '../../internal/frontend/clientapp/dist/',
  server: '../../internal/frontend/serverapp/dist/',
};
const apps = process.argv.slice(2);
for (const app of apps.length > 0 ? apps : Object.keys(targets)) {
  if (!(app in targets)) {
    throw new Error(`copy-dist: unknown app ${app}`);
  }
  const source = new URL(`../dist/${app}/`, import.meta.url);
  if (!existsSync(source)) {
    throw new Error(
      `copy-dist: ${source.pathname} does not exist; build it first`,
    );
  }
  const destination = new URL(targets[app], import.meta.url);
  rmSync(destination, { recursive: true, force: true });
  cpSync(source, destination, { recursive: true });
}
