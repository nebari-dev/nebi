// The little of pixi.toml the new-version form needs, without a TOML
// library: read the platforms, the channels and the [dependencies] table,
// and write the platforms and [dependencies] back into the text, keeping
// every other line as it is. The API's own reading (GET .../spec) is what
// the form starts from; this is for switching between the form and the
// pixi.toml editor. A package is the create form's PackageRow, and the
// operators, platforms and names are the create form's too
// (../project-create/manifest.ts). Tested in toml.test.ts.

import { type PackageRow, writtenConstraint } from '../project-create/manifest';

export interface ReadManifest {
  /** Whether there is a [workspace] or [project] table. */
  hasWorkspace: boolean;
  platforms: string[];
  channels: string[];
  dependencies: PackageRow[];
  /** Dependencies the form can't show: with a build, a channel, a path, a dotted key... */
  unsupported: string[];
}

const HEADER = /^\s*\[\s*([^\]]+?)\s*\]\s*(#.*)?$/;
const ARRAY_HEADER = /^\s*\[\[/;

/** The table a header line opens, or null when the line is no header. */
function header(line: string): string | null {
  if (ARRAY_HEADER.test(line)) return '[[array]]';
  const m = HEADER.exec(line);
  return m ? m[1].replace(/["'\s]/g, '') : null;
}

const isWorkspace = (table: string | null) =>
  table === 'workspace' || table === 'project';

/** The quoted strings of a TOML array's text. */
function strings(text: string): string[] {
  const out: string[] = [];
  const re = /"((?:[^"\\]|\\.)*)"|'([^']*)'/g;
  let m: RegExpExecArray | null = re.exec(text);
  while (m) {
    out.push(m[1] ?? m[2]);
    m = re.exec(text);
  }
  return out;
}

/** A key = [ ... ] array that may run over several lines, from line i. */
function arrayAt(lines: string[], i: number): { text: string; end: number } {
  let text = lines[i].slice(lines[i].indexOf('=') + 1);
  let end = i;
  let depth =
    (text.match(/\[/g) ?? []).length - (text.match(/\]/g) ?? []).length;
  while (depth > 0 && end + 1 < lines.length) {
    end++;
    const line = lines[end].replace(/#.*$/, '');
    text += `\n${line}`;
    depth +=
      (line.match(/\[/g) ?? []).length - (line.match(/\]/g) ?? []).length;
  }
  return { text, end };
}

// A key is one or more parts joined by dots, each bare or quoted.
const PART = String.raw`(?:"(?:[^"\\]|\\.)*"|'[^']*'|[A-Za-z0-9_-]+)`;
const KEY = new RegExp(String.raw`^\s*(${PART}(?:\s*\.\s*${PART})*)\s*=`);
const unquote = (part: string) =>
  /^["']/.test(part) ? part.slice(1, -1) : part;

/**
 * The parts of a line's key, or null when the line has none. A dotted key
 * such as numpy.version has more than one part; "odd.name" has one.
 */
function keyOf(line: string): string[] | null {
  const m = KEY.exec(line);
  if (!m) return null;
  return [...m[1].matchAll(new RegExp(PART, 'g'))].map((p) => unquote(p[0]));
}

/** Reads what the form shows from a pixi.toml. */
export function readManifest(text: string): ReadManifest {
  const lines = text.split('\n');
  const out: ReadManifest = {
    hasWorkspace: false,
    platforms: [],
    channels: [],
    dependencies: [],
    unsupported: [],
  };
  let table: string | null = null;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const h = header(line);
    if (h !== null) {
      table = h;
      if (isWorkspace(h)) out.hasWorkspace = true;
      continue;
    }
    const parts = keyOf(line);
    if (!parts) continue;
    const key = parts[0];
    if (table === 'dependencies' && parts.length > 1) {
      // A dotted key, such as numpy.version: more than the form shows, as
      // on the create page.
      if (!out.unsupported.includes(key)) out.unsupported.push(key);
      continue;
    }
    if (
      isWorkspace(table) &&
      parts.length === 1 &&
      (key === 'platforms' || key === 'channels')
    ) {
      const { text: array, end } = arrayAt(lines, i);
      if (key === 'platforms') out.platforms = strings(array);
      else out.channels = strings(array);
      i = end;
    } else if (table === 'dependencies') {
      const value = line
        .slice(line.indexOf('=') + 1)
        .replace(/#.*$/, '')
        .trim();
      if (value.startsWith('{')) {
        const version = /\bversion\s*=\s*"([^"]*)"/.exec(value);
        const keys = [...value.matchAll(/([A-Za-z_-]+)\s*=/g)].map((m) => m[1]);
        if (version && keys.every((k) => k === 'version')) {
          out.dependencies.push({
            name: key,
            constraint: version[1] || '*',
          });
        } else {
          out.unsupported.push(key);
        }
      } else {
        const [spec] = strings(value);
        if (spec === undefined) out.unsupported.push(key);
        else out.dependencies.push({ name: key, constraint: spec || '*' });
      }
    }
  }
  return out;
}

const quote = (s: string) =>
  `"${s.replace(/\\/g, '\\\\').replace(/"/g, '\\"')}"`;
const bareKey = (s: string) => (/^[A-Za-z0-9_-]+$/.test(s) ? s : quote(s));

/**
 * Writes the platforms and the [dependencies] table into a pixi.toml,
 * keeping every other line, comment and table as it is.
 */
export function patchManifest(
  text: string,
  change: { platforms: string[]; dependencies: PackageRow[] },
): string {
  const lines = text.split('\n');
  const platformsLine = `platforms = [${change.platforms.map(quote).join(', ')}]`;
  const depLines = change.dependencies.map(
    (d) => `${bareKey(d.name)} = ${quote(writtenConstraint(d.constraint))}`,
  );
  const out: string[] = [];
  let table: string | null = null;
  let wroteDeps = false;
  let wrotePlatforms = false;
  let workspaceHeaderAt = -1;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const h = header(line);
    if (h !== null) {
      table = h;
      out.push(line);
      if (isWorkspace(h) && workspaceHeaderAt === -1) {
        workspaceHeaderAt = out.length;
      }
      if (h === 'dependencies') {
        out.push(...depLines);
        wroteDeps = true;
        // Skip the old body up to the next table, keeping the blank lines
        // before it.
        let j = i + 1;
        while (j < lines.length && header(lines[j]) === null) j++;
        let k = j;
        while (k - 1 > i && lines[k - 1].trim() === '') k--;
        for (let b = k; b < j; b++) out.push(lines[b]);
        i = j - 1;
      }
      continue;
    }
    const parts = keyOf(line);
    if (isWorkspace(table) && parts?.length === 1 && parts[0] === 'platforms') {
      const { end } = arrayAt(lines, i);
      out.push(platformsLine);
      wrotePlatforms = true;
      i = end;
      continue;
    }
    out.push(line);
  }
  if (!wrotePlatforms && workspaceHeaderAt !== -1) {
    out.splice(workspaceHeaderAt, 0, platformsLine);
  }
  if (!wroteDeps && depLines.length > 0) {
    while (out.length > 0 && out[out.length - 1].trim() === '') out.pop();
    out.push('', '[dependencies]', ...depLines, '');
  }
  return out.join('\n');
}

const list = (names: string[]) =>
  names.length <= 2
    ? names.join(' and ')
    : `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`;

/**
 * A description suggested from the package changes, as the prototype's:
 * "Added scipy and removed rich". Null when no package changed.
 */
export function describeChanges(
  before: PackageRow[],
  after: PackageRow[],
): string | null {
  const was = new Map(before.map((p) => [p.name, p.constraint]));
  const now = new Map(after.map((p) => [p.name, p.constraint]));
  const added = after.filter((p) => !was.has(p.name)).map((p) => p.name);
  const removed = before.filter((p) => !now.has(p.name)).map((p) => p.name);
  const changed = after
    .filter((p) => was.has(p.name) && was.get(p.name) !== p.constraint)
    .map((p) => p.name);
  const parts = [
    added.length ? `added ${list(added)}` : null,
    removed.length ? `removed ${list(removed)}` : null,
    changed.length ? `changed ${list(changed)}` : null,
  ].filter((p): p is string => p !== null);
  if (parts.length === 0) return null;
  const text = parts.join(', ');
  return text.charAt(0).toUpperCase() + text.slice(1);
}
