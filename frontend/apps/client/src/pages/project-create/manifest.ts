// What the create form knows about pixi.toml, platforms, version
// constraints and tags: the form's defaults, the pixi.toml it writes from
// the form, and the reading of a pixi.toml back into the form, which says
// what the form cannot show. Plain functions, so the new-version editor can
// use them too.

/** One package of the form: its name and its constraint as written. */
export interface PackageRow {
  name: string;
  /** As pixi.toml has it: ">=3.11", "1.2.*", or "*" for any version. */
  constraint: string;
}

/** What the form's Environment and Packages sections edit. */
export interface EnvironmentDraft {
  channels: string[];
  platforms: string[];
  packages: PackageRow[];
}

export const DEFAULT_CHANNELS = ['conda-forge'];
export const DEFAULT_PACKAGES: PackageRow[] = [
  { name: 'python', constraint: '>=3.11' },
];
/** The first version is always the latest: the tag is shown, never sent. */
export const LATEST_TAG = 'latest';
export const DEFAULT_TAGS = [LATEST_TAG];
export const DEFAULT_DESCRIPTION = 'Initial project creation';

// Platforms.

/** The friendly names of the common pixi platforms, in the picker's order. */
export const PLATFORM_NAMES: Readonly<Record<string, string>> = {
  'linux-64': 'Linux',
  'linux-aarch64': 'Linux ARM',
  'osx-64': 'macOS Intel',
  'osx-arm64': 'macOS Apple silicon',
  'win-64': 'Windows',
};

/** "osx-arm64 · this machine", "linux-64 · Linux", or the name alone. */
export function platformLabel(platform: string, machine: string): string {
  if (platform === machine) return `${platform} · this machine`;
  const name = PLATFORM_NAMES[platform];
  return name ? `${platform} · ${name}` : platform;
}

/** Whether text looks like a pixi platform name, such as linux-ppc64le. */
export function isPlatformName(text: string): boolean {
  return /^[a-z0-9]+(-[a-z0-9]+)+$/.test(text);
}

// Version constraints.

/** The operators of the version picker and what each means. */
export const VERSION_OPERATORS: ReadonlyArray<readonly [string, string]> = [
  ['none', 'the version as written'],
  ['>=', 'at least'],
  ['==', 'exactly'],
  ['<=', 'at most'],
  ['>', 'newer than'],
  ['<', 'older than'],
  ['!=', 'anything but'],
  ['~=', 'compatible with'],
];

export const operatorLabel = (operator: string) =>
  operator === 'none' ? 'None' : operator;

/**
 * An operator and a version as one constraint. With no version it is "*",
 * or the operator alone when one is chosen: a constraint that is not
 * complete yet (see versionMissing).
 */
export function joinConstraint(operator: string, version: string): string {
  const v = version.trim();
  if (!v) return operator === 'none' ? '*' : operator;
  if (/^[<>=!~]/.test(v) || operator === 'none') return v;
  return `${operator}${v}`;
}

/** A constraint as the picker shows it: its operator and the rest. */
export function splitConstraint(constraint: string): [string, string] {
  if (!constraint || constraint === '*') return ['none', ''];
  const operator = VERSION_OPERATORS.find(
    ([op]) => op !== 'none' && constraint.startsWith(op),
  )?.[0];
  return operator
    ? [operator, constraint.slice(operator.length)]
    : ['none', constraint];
}

/** Whether a constraint is an operator with no version to apply it to. */
export function versionMissing(constraint: string): boolean {
  const [operator, version] = splitConstraint(constraint.trim());
  return operator !== 'none' && !version.trim();
}

/** The packages whose operator has no version, by name. */
export const packagesMissingVersion = (packages: PackageRow[]): string[] =>
  packages.filter((p) => versionMissing(p.constraint)).map((p) => p.name);

/** What the form says of them, or null when there are none. */
export function missingVersionError(names: string[]): string | null {
  if (names.length === 0) return null;
  const listed =
    names.length <= 2
      ? names.join(' and ')
      : `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`;
  return `Enter a version for ${listed}, or set ${
    names.length === 1 ? 'its' : 'their'
  } operator to None to allow any version.`;
}

/** A constraint as pixi.toml takes it: "*" when it has no version. */
export const writtenConstraint = (constraint: string): string =>
  !constraint || versionMissing(constraint) ? '*' : constraint;

/** A row as the API's PackageSpec: operator and constraint apart. */
export function packageSpec(row: PackageRow): {
  name: string;
  operator?: string;
  constraint?: string;
} {
  const [operator, version] = splitConstraint(row.constraint);
  if (!version) return { name: row.name };
  if (operator === 'none') return { name: row.name, constraint: version };
  return { name: row.name, operator, constraint: version };
}

/** A package name the form takes: letters, digits, "-", "_" and ".". */
export const PACKAGE_NAME = /^[A-Za-z0-9_.-]+$/;

// Tags.

const TAG_CHARACTERS = /^[A-Za-z0-9._-]+$/;

/**
 * Why a tag cannot be used, or null. The rule is the API's (the OCI tag
 * grammar, and none of the reserved names); the words are the prototype's
 * where it has them.
 */
export function tagProblem(tag: string): string | null {
  if (!TAG_CHARACTERS.test(tag)) {
    return `“${tag}” can’t be used: tags use letters, numbers, dots, hyphens and underscores.`;
  }
  if (/^[.-]/.test(tag)) {
    return `“${tag}” can’t be used: tags must start with a letter, a number or an underscore.`;
  }
  if (tag.length > 128) {
    return `“${tag}” can’t be used: tags are at most 128 characters.`;
  }
  const lower = tag.toLowerCase();
  if (lower === LATEST_TAG) {
    return `“${tag}” can’t be used: latest always names the newest version.`;
  }
  if (lower.startsWith('sha-')) {
    return `“${tag}” can’t be used: tags starting with sha- are kept for Nebi.`;
  }
  if (/^[0-9a-f]{64}$/.test(lower)) {
    return `“${tag}” can’t be used: it looks like a version ID.`;
  }
  return null;
}

// Writing pixi.toml.

const tomlString = (text: string) =>
  `"${text.replace(/\\/g, '\\\\').replace(/"/g, '\\"')}"`;
const tomlKey = (key: string) =>
  /^[A-Za-z0-9_-]+$/.test(key) ? key : tomlString(key);
const tomlArray = (items: string[]) => `[${items.map(tomlString).join(', ')}]`;

/** The pixi.toml of a new project, from the form. */
export function manifestFor(
  name: string,
  { channels, platforms, packages }: EnvironmentDraft,
): string {
  const dependencies = packages
    .map(
      (p) =>
        `${tomlKey(p.name)} = ${tomlString(writtenConstraint(p.constraint))}`,
    )
    .join('\n');
  return `[workspace]
name = ${tomlString(name)}
channels = ${tomlArray(channels)}
platforms = ${tomlArray(platforms)}

[dependencies]
${dependencies}
`;
}

/** pixi.toml with the name of its [workspace] (or [project]) table set. */
export function withManifestName(manifest: string, name: string): string {
  let table = '';
  return manifest
    .split('\n')
    .map((line) => {
      const header = line.match(/^\s*\[([^\]]+)\]/);
      if (header) table = header[1].trim();
      if (
        (table === 'workspace' || table === 'project') &&
        /^\s*name\s*=/.test(line)
      ) {
        return `name = ${tomlString(name)}`;
      }
      return line;
    })
    .join('\n');
}

// Reading pixi.toml.

/** What the form can take from a pixi.toml, and what it leaves out. */
export interface ReadManifest {
  name: string | null;
  draft: EnvironmentDraft;
  /** Whether it has a [workspace] or [project] table. */
  hasWorkspace: boolean;
  /**
   * What the form cannot show and leaves out when it takes over: tables
   * such as "[tasks]", and keys such as "[workspace] version" or
   * "[dependencies] numpy" (a dependency with more than a version).
   */
  dropped: string[];
}

/** Drops a comment, leaving a # inside a string alone. */
function stripComment(line: string): string {
  let quote: string | null = null;
  for (let i = 0; i < line.length; i++) {
    const c = line[i];
    if (quote) {
      if (c === '\\' && quote === '"') i++;
      else if (c === quote) quote = null;
    } else if (c === '"' || c === "'") quote = c;
    else if (c === '#') return line.slice(0, i);
  }
  return line;
}

/** How many brackets and braces a line opens, outside strings. */
function depthChange(line: string): number {
  let depth = 0;
  let quote: string | null = null;
  for (let i = 0; i < line.length; i++) {
    const c = line[i];
    if (quote) {
      if (c === '\\' && quote === '"') i++;
      else if (c === quote) quote = null;
    } else if (c === '"' || c === "'") quote = c;
    else if (c === '[' || c === '{') depth++;
    else if (c === ']' || c === '}') depth--;
  }
  return depth;
}

/** A TOML string value, or null when the text is not one string. */
function readString(text: string): string | null {
  const t = text.trim();
  if (t.length >= 2 && t.startsWith("'") && t.endsWith("'")) {
    return t.slice(1, -1);
  }
  if (t.length >= 2 && t.startsWith('"') && t.endsWith('"')) {
    return t.slice(1, -1).replace(/\\(["\\])/g, '$1');
  }
  return null;
}

/** Splits the inside of an array or inline table at commas outside strings and brackets. */
function splitTop(inner: string): string[] {
  const parts: string[] = [];
  let depth = 0;
  let quote: string | null = null;
  let start = 0;
  for (let i = 0; i < inner.length; i++) {
    const c = inner[i];
    if (quote) {
      if (c === '\\' && quote === '"') i++;
      else if (c === quote) quote = null;
    } else if (c === '"' || c === "'") quote = c;
    else if (c === '[' || c === '{') depth++;
    else if (c === ']' || c === '}') depth--;
    else if (c === ',' && depth === 0) {
      parts.push(inner.slice(start, i));
      start = i + 1;
    }
  }
  parts.push(inner.slice(start));
  return parts.map((p) => p.trim()).filter(Boolean);
}

/** An array of strings, or null when the value is not one. */
function readStringArray(text: string): string[] | null {
  const t = text.trim();
  if (!t.startsWith('[') || !t.endsWith(']')) return null;
  const items = splitTop(t.slice(1, -1)).map(readString);
  return items.every((s) => s !== null) ? (items as string[]) : null;
}

/** An inline table's keys and raw values, or null when the value is not one. */
function readInlineTable(text: string): Map<string, string> | null {
  const t = text.trim();
  if (!t.startsWith('{') || !t.endsWith('}')) return null;
  const table = new Map<string, string>();
  for (const part of splitTop(t.slice(1, -1))) {
    const pair = splitKeyValue(part);
    if (pair) table.set(pair[0], pair[1]);
  }
  return table;
}

/** A line's key, unquoted, and its value; null when it is no key = value. */
function splitKeyValue(line: string): [string, string] | null {
  const quoted = line.match(/^\s*("(?:[^"\\]|\\.)*"|'[^']*')\s*=\s*([\s\S]*)$/);
  if (quoted) return [readString(quoted[1]) ?? '', quoted[2].trim()];
  const bare = line.match(/^\s*([A-Za-z0-9_.-]+)\s*=\s*([\s\S]*)$/);
  return bare ? [bare[1], bare[2].trim()] : null;
}

/** Whether a line ends inside a string: a quote opened and not closed. */
function endsInString(line: string): boolean {
  let quote: string | null = null;
  for (let i = 0; i < line.length; i++) {
    const c = line[i];
    if (quote) {
      if (c === '\\' && quote === '"') i++;
      else if (c === quote) quote = null;
    } else if (c === '#') return false;
    else if (c === '"' || c === "'") quote = c;
  }
  return quote !== null;
}

/**
 * The first syntax error of a pixi.toml the forms can tell, in words, or
 * null: a bracket or brace never closed, a string never closed, or a line
 * that is neither a [table] nor a key = value. Not a full TOML parser:
 * the API reads the file and refuses what it can't (invalid_manifest).
 */
export function tomlSyntaxError(manifest: string): string | null {
  const raw = manifest.split('\n');
  let start = 0;
  let pending = '';
  let depth = 0;
  // A multi-line string (""" or '''), which is not checked: its lines
  // are text.
  let multi: string | null = null;
  for (let i = 0; i < raw.length; i++) {
    if (multi) {
      if (raw[i].includes(multi)) multi = null;
      continue;
    }
    const triple = raw[i].match(/"""|'''/);
    if (triple) {
      if (raw[i].split(triple[0]).length % 2 === 0) multi = triple[0];
      continue;
    }
    if (endsInString(raw[i])) {
      return `pixi.toml has a syntax error on line ${i + 1}: a string isn’t closed.`;
    }
    const line = stripComment(raw[i]);
    if (!pending && !line.trim()) continue;
    if (!pending) start = i;
    pending = pending ? `${pending} ${line.trim()}` : line.trim();
    depth += depthChange(line);
    if (depth < 0) {
      return `pixi.toml has a syntax error on line ${i + 1}: a bracket is closed that wasn’t opened.`;
    }
    if (depth > 0 && !/^\[/.test(pending)) continue;
    if (depth > 0) {
      return `pixi.toml has a syntax error on line ${i + 1}: a table name isn’t closed with “]”.`;
    }
    if (!/^\[\[?[^\]]+\]\]?$/.test(pending) && !splitKeyValue(pending)) {
      return `pixi.toml has a syntax error on line ${start + 1}: it isn’t a [table] or a key = value.`;
    }
    pending = '';
  }
  if (pending) {
    return `pixi.toml has a syntax error on line ${start + 1}: a “[” or “{” is never closed.`;
  }
  return null;
}

const WORKSPACE_KEYS = new Set(['name', 'channels', 'platforms']);

/**
 * Reads what the form can show from a pixi.toml: the name, channels and
 * platforms of [workspace] (or [project]) and the conda dependencies of
 * [dependencies]. Everything else is listed in dropped.
 */
export function readManifest(manifest: string): ReadManifest {
  const read: ReadManifest = {
    name: null,
    draft: { channels: [], platforms: [], packages: [] },
    hasWorkspace: false,
    dropped: [],
  };
  const drop = (what: string) => {
    if (!read.dropped.includes(what)) read.dropped.push(what);
  };

  // Logical lines: comments dropped, arrays and inline tables joined.
  const lines: string[] = [];
  let pending = '';
  let depth = 0;
  for (const raw of manifest.split('\n')) {
    const line = stripComment(raw);
    if (!pending && !line.trim()) continue;
    pending = pending ? `${pending} ${line.trim()}` : line.trim();
    depth += depthChange(line);
    if (depth <= 0 || /^\[/.test(pending)) {
      lines.push(pending);
      pending = '';
      depth = 0;
    }
  }
  if (pending) lines.push(pending);

  let table = '';
  for (const line of lines) {
    const arrayTable = line.match(/^\[\[([^\]]+)\]\]$/);
    if (arrayTable) {
      table = `[[${arrayTable[1].trim()}]]`;
      drop(table);
      continue;
    }
    const header = line.match(/^\[([^\]]+)\]$/);
    if (header) {
      table = header[1].trim();
      if (table === 'workspace' || table === 'project') {
        read.hasWorkspace = true;
      } else if (table !== 'dependencies') {
        drop(`[${table}]`);
      }
      continue;
    }
    const pair = splitKeyValue(line);
    if (!pair) continue;
    const [key, value] = pair;
    if (table === 'workspace' || table === 'project') {
      if (key === 'name') {
        read.name = readString(value);
      } else if (key === 'channels' || key === 'platforms') {
        const items = readStringArray(value);
        if (items) {
          read.draft[key] = items;
        } else {
          drop(`[${table}] ${key}`);
        }
      }
      if (!WORKSPACE_KEYS.has(key)) drop(`[${table}] ${key}`);
    } else if (table === 'dependencies') {
      if (key.includes('.') && !/^["']/.test(line.trim())) {
        // A dotted key, such as numpy.version: more than the form shows.
        drop(`[dependencies] ${key.split('.')[0]}`);
        continue;
      }
      const constraint = readString(value);
      if (constraint !== null) {
        read.draft.packages.push({ name: key, constraint: constraint || '*' });
        continue;
      }
      const inline = readInlineTable(value);
      const version = inline?.get('version');
      read.draft.packages.push({
        name: key,
        constraint: (version && readString(version)) || '*',
      });
      if (!inline || [...inline.keys()].some((k) => k !== 'version')) {
        drop(`[dependencies] ${key}`);
      }
    } else if (!table) {
      drop(key);
    }
  }
  return read;
}
