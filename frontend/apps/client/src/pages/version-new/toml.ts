// The little of pixi.toml the new-version form needs, without a TOML
// library: read the platforms, the channels and the [dependencies] table,
// and write the platforms and [dependencies] back into the text, keeping
// every other line as it is. The API's own reading (GET .../spec) is what
// the form starts from; this is for switching between the form and the
// pixi.toml editor. Tested in toml.test.ts.

/** A package of [dependencies] as the form edits it: its name and its spec. */
export interface FormPackage {
  name: string;
  /** The version spec as written: ">=2.0", "3.12.*", or "*" for any. */
  spec: string;
}

export interface ReadManifest {
  /** Whether there is a [workspace] or [project] table. */
  hasWorkspace: boolean;
  platforms: string[];
  channels: string[];
  dependencies: FormPackage[];
  /** Dependencies the form can't show: with a build, a channel, a path... */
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

const keyOf = (line: string) => {
  const m = /^\s*("([^"]+)"|'([^']+)'|[A-Za-z0-9_.-]+)\s*=/.exec(line);
  if (!m) return null;
  return m[2] ?? m[3] ?? m[1];
};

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
    const key = keyOf(line);
    if (!key) continue;
    if (isWorkspace(table) && (key === 'platforms' || key === 'channels')) {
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
          out.dependencies.push({ name: key, spec: version[1] || '*' });
        } else {
          out.unsupported.push(key);
        }
      } else {
        const [spec] = strings(value);
        if (spec === undefined) out.unsupported.push(key);
        else out.dependencies.push({ name: key, spec: spec || '*' });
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
  change: { platforms: string[]; dependencies: FormPackage[] },
): string {
  const lines = text.split('\n');
  const platformsLine = `platforms = [${change.platforms.map(quote).join(', ')}]`;
  const depLines = change.dependencies.map(
    (d) => `${bareKey(d.name)} = ${quote(d.spec || '*')}`,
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
    const key = keyOf(line);
    if (isWorkspace(table) && key === 'platforms') {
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

/** The operators of the form's version select, with their meaning. */
export const OPERATORS: [string, string][] = [
  ['none', 'the version as written'],
  ['>=', 'at least'],
  ['==', 'exactly'],
  ['<=', 'at most'],
  ['>', 'newer than'],
  ['<', 'older than'],
  ['!=', 'anything but'],
  ['~=', 'compatible with'],
];

/** "None" for the operator that uses the version as written. */
export const operatorLabel = (op: string) => (op === 'none' ? 'None' : op);

/** A spec split into the form's operator and version: ">=2.0" gives [">=", "2.0"]. */
export function splitSpec(spec: string): [string, string] {
  if (!spec || spec === '*') return ['none', ''];
  const op = OPERATORS.find(([o]) => o !== 'none' && spec.startsWith(o))?.[0];
  return op ? [op, spec.slice(op.length)] : ['none', spec];
}

/** The spec of an operator and a version: blank is any version, "*". */
export function joinSpec(op: string, version: string): string {
  const v = version.trim();
  if (!v) return '*';
  if (op === 'none' || /^[<>=!~]/.test(v)) return v;
  return `${op}${v}`;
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
  before: FormPackage[],
  after: FormPackage[],
): string | null {
  const was = new Map(before.map((p) => [p.name, p.spec]));
  const now = new Map(after.map((p) => [p.name, p.spec]));
  const added = after.filter((p) => !was.has(p.name)).map((p) => p.name);
  const removed = before.filter((p) => !now.has(p.name)).map((p) => p.name);
  const changed = after
    .filter((p) => was.has(p.name) && was.get(p.name) !== p.spec)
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

/** The names of the common platforms, as the prototype's list shows them. */
export const PLATFORM_NAMES: Record<string, string> = {
  'linux-64': 'Linux',
  'linux-aarch64': 'Linux ARM',
  'osx-64': 'macOS Intel',
  'osx-arm64': 'macOS Apple silicon',
  'win-64': 'Windows',
};

/** "linux-64 · Linux", or the name alone for an uncommon platform. */
export const platformLabel = (p: string) =>
  PLATFORM_NAMES[p] ? `${p} · ${PLATFORM_NAMES[p]}` : p;

/** Whether a typed name looks like one of pixi's platforms: linux-ppc64le. */
export const isPlatformName = (s: string) => /^[a-z0-9]+(-[a-z0-9]+)+$/.test(s);

/** Package names: letters, numbers, hyphens, underscores or dots. */
export const isPackageName = (s: string) => /^[A-Za-z0-9_.-]+$/.test(s);
