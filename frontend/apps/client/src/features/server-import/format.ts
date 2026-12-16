// How the server pieces put a server's URL, a time and the owners of a
// server project into words, as the prototype's Server page does.
import type { Schemas } from '@/api/types';

export type ServerSubject = Schemas['api.ServerSubject'];

/** A server's URL as the page names it: its host, as the server pill has it. */
export function hostOf(url: string | undefined | null): string {
  if (!url) return '';
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

/**
 * The host of what the user typed in the Server URL field, for an error
 * that names it: "nebi.down.example" of "https://nebi.down.example/nebi".
 */
export function typedHost(typed: string): string {
  return (
    typed
      .trim()
      .replace(/^https?:\/\//i, '')
      .split('/')[0] ?? ''
  );
}

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`;

/**
 * When something happened, as the prototype's latest version line has it:
 * "just now", "5 minutes ago", "2 hours ago", "yesterday", "3 days ago",
 * then the date, "12 Nov" (with the year when it is not this year).
 */
export function ago(iso: string | undefined | null, now = Date.now()): string {
  if (!iso) return '';
  const at = new Date(iso);
  const time = at.getTime();
  if (Number.isNaN(time)) return '';
  const diff = Math.max(0, now - time);
  if (diff < MINUTE) return 'just now';
  if (diff < HOUR) return `${plural(Math.floor(diff / MINUTE), 'minute')} ago`;
  if (diff < DAY) return `${plural(Math.floor(diff / HOUR), 'hour')} ago`;
  if (diff < 2 * DAY) return 'yesterday';
  if (diff < 7 * DAY) return `${Math.floor(diff / DAY)} days ago`;
  const sameYear = at.getFullYear() === new Date(now).getFullYear();
  return at.toLocaleDateString('en-GB', {
    day: 'numeric',
    month: 'short',
    ...(sameYear ? {} : { year: 'numeric' }),
  });
}

/**
 * When the server's project list was last read, as "Last synced" has it:
 * "Just now", "2 minutes ago", "3 hours ago", "4 days ago", or "Never".
 */
export function lastSynced(
  iso: string | undefined | null,
  now = Date.now(),
): string {
  if (!iso) return 'Never';
  const time = new Date(iso).getTime();
  if (Number.isNaN(time)) return 'Never';
  const diff = Math.max(0, now - time);
  if (diff < MINUTE) return 'Just now';
  if (diff < HOUR) return `${plural(Math.floor(diff / MINUTE), 'minute')} ago`;
  if (diff < DAY) return `${plural(Math.floor(diff / HOUR), 'hour')} ago`;
  return `${plural(Math.floor(diff / DAY), 'day')} ago`;
}

/** A moment as a clock time today, else with its date: "10:01", "12 Nov, 10:01". */
export function clockTime(
  iso: string | undefined | null,
  now = Date.now(),
): string {
  if (!iso) return '';
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return '';
  const time = at.toLocaleTimeString('en-GB', {
    hour: '2-digit',
    minute: '2-digit',
  });
  if (at.toDateString() === new Date(now).toDateString()) return time;
  return `${at.toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })}, ${time}`;
}

/**
 * An owner (or any user or group of the server) by name: the user's
 * username, "(you)" after the signed-in user (me is their server user
 * ID), "(group)" after a group, and for one the server no longer has,
 * "unknown user" or "unknown group".
 */
export function subjectName(
  subject: ServerSubject,
  me: string | undefined,
): string {
  const group = subject.kind === 'group';
  const name = subject.name || (group ? 'unknown group' : 'unknown user');
  if (group) return `${name} (group)`;
  if (me && subject.id === me) return `${name} (you)`;
  return name;
}

/** The name to offer: the server's name, else the first free "name-N". */
export function defaultImportName(
  serverName: string,
  kind: 'import-install' | 'import' | 'copy',
  taken: (name: string) => boolean,
): string {
  if (kind !== 'copy' && !taken(serverName)) return serverName;
  for (let n = 2; ; n++) {
    const candidate = `${serverName}-${n}`;
    if (!taken(candidate)) return candidate;
  }
}

type LinkSync = Schemas['api.ServerLinkSync'];

const count = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`;

/** Where the project is against the server's line, in words. */
export function syncText(sync: LinkSync): string {
  const unpushed = sync.unpushed ?? 0;
  const missing = sync.missing ?? 0;
  let text: string;
  switch (sync.state) {
    case 'in_sync':
      text = 'In sync';
      break;
    case 'ahead':
      text = `${count(unpushed, 'version')} not pushed`;
      break;
    case 'behind':
      text = `${count(missing, 'new version')} on the server`;
      break;
    case 'diverged':
      text = `Out of sync: ${count(unpushed, 'version')} not pushed, ${count(missing, 'new version')} on the server`;
      break;
    case 'gone':
      return 'Deleted on the server';
    case 'denied':
      return 'Access removed';
    default:
      text = 'Not known';
  }
  const tags = sync.tags_not_in_sync ?? 0;
  return tags > 0 ? `${text}. ${count(tags, 'tag')} differ` : text;
}
