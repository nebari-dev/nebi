// The words of the sync toasts and dialogs, as the prototype has them
// (prototype/STRINGS.md, "Sync" and "Toasts and job messages"), and the
// readers of a sync job's result. Pure functions, tested in words.test.ts.
import { versionName } from '@nebi/ui/lib/version-name';
import type { Job } from '@/api/types';
import { codeText } from '@/lib/errors';
import type { MissingVersion, TagSync } from './store';

/** "1 version", "3 versions". */
export function versions(n: number): string {
  return n === 1 ? '1 version' : `${n} versions`;
}

/** "1 version is still only on this machine.", or that all is in sync. */
export function stillHere(n: number): string {
  if (n === 0) return 'This machine and the server are in sync.';
  return `${n === 1 ? '1 version is' : `${n} versions are`} still only on this machine.`;
}

/** What a completed push did (api.PushResult in Job.result). */
export interface PushResult {
  createdProject: boolean;
  linkedProject: boolean;
  pushed: string[];
  tags: number;
}

const strings = (value: unknown): string[] =>
  Array.isArray(value)
    ? value.filter((v): v is string => typeof v === 'string')
    : [];

/**
 * The result of a completed push job. The spec types Job.result loosely
 * (an array or an object): the fields are read as the Go type has them.
 */
export function pushResult(job: Pick<Job, 'result'>): PushResult {
  const r = (job.result ?? {}) as Record<string, unknown>;
  return {
    createdProject: r.created_project === true,
    linkedProject: r.linked_project === true,
    pushed: strings(r.pushed),
    tags: Array.isArray(r.tags) ? r.tags.length : 0,
  };
}

/** The result of a completed rebase job: each moved version's old ID to its new one. */
export function rebaseResult(job: Pick<Job, 'result'>): Map<string, string> {
  const out = new Map<string, string>();
  const list = Array.isArray(job.result) ? (job.result as unknown[]) : [];
  for (const item of list) {
    const r = (item ?? {}) as Record<string, unknown>;
    if (typeof r.old_id === 'string' && typeof r.new_id === 'string') {
      out.set(r.old_id, r.new_id);
    }
  }
  return out;
}

/** The missing versions in a not_latest or diverged job's details. */
export function missingOf(
  details: Record<string, unknown> | null | undefined,
): MissingVersion[] {
  const list = details?.missing;
  return Array.isArray(list) ? (list as MissingVersion[]) : [];
}

/** The tags in a tag_conflict job's details. */
export function tagsOf(
  details: Record<string, unknown> | null | undefined,
): TagSync[] {
  const list = details?.tags;
  return Array.isArray(list) ? (list as TagSync[]) : [];
}

/** A tag as the dialog showed it, for overwrite_tags_seen and reset_tags_seen. */
export function seen(tags: TagSync[]) {
  return tags.map((t) => ({
    name: t.name ?? '',
    version_id: t.version_id ?? '',
    server_version_id: t.server_version_id ?? '',
  }));
}

type Named = { id: string; description?: string | null };

/**
 * The toast of a completed push: "Project created on the server",
 * "Version pushed", "3 versions pushed", or "Tags pushed", and what is
 * still only on this machine. `byId` names the versions; `left` counts the
 * unpushed versions the push did not take.
 */
export function pushedToast(
  result: PushResult,
  {
    serverName,
    byId,
    left,
  }: { serverName: string; byId: Map<string, Named>; left: number },
): { title: string; description: string } {
  const n = result.pushed.length;
  if (result.createdProject) {
    return {
      title: 'Project created on the server',
      description: `${serverName} · ${versions(n)}`,
    };
  }
  if (result.linkedProject) {
    return {
      title: 'Project linked on the server',
      description: `${serverName} · ${stillHere(left)}`,
    };
  }
  if (n === 0) return { title: 'Tags pushed', description: stillHere(left) };
  const one = n === 1 ? byId.get(result.pushed[0]) : undefined;
  return {
    title: n === 1 ? 'Version pushed' : `${n} versions pushed`,
    description: one
      ? `${versionName(one)}. ${stillHere(left)}`
      : stillHere(left),
  };
}

/** The toast of a push that follows "Keep mine and push". */
export function pushedAfterRebaseToast(
  pushed: number,
  left: number,
): { title: string; description: string } {
  return {
    title: pushed === 1 ? 'Version pushed' : `${pushed} versions pushed`,
    description:
      left === 0
        ? pushed === 1
          ? 'It’s now the latest on the server.'
          : 'They’re now the latest on the server.'
        : `Your other ${left === 1 ? 'version is' : `${left} versions are`} still only on this machine.`,
  };
}

/**
 * The toast of a completed pull: what the server had that this machine
 * lacked, read just before the pull, and how many tags were put back.
 */
export function pulledToast(
  missing: MissingVersion[],
  resetTags = 0,
): { title: string; description: string } {
  if (missing.length === 0 && resetTags > 0) {
    return {
      title:
        resetTags === 1
          ? 'Tag updated from the server'
          : `${resetTags} tags updated from the server`,
      description: 'Versions didn’t change.',
    };
  }
  if (missing.length === 0) {
    return {
      title: 'No new versions on the server',
      description: 'This project already has every version.',
    };
  }
  if (missing.length === 1) {
    const [one] = missing;
    return {
      title: 'New version pulled',
      description: one.id
        ? `${versionName({ id: one.id, description: one.description })}. Nothing was installed.`
        : 'Nothing was installed.',
    };
  }
  return {
    title: `${missing.length} new versions pulled`,
    description: 'They’re in the version list. Nothing was installed.',
  };
}

/** "Your version is" / "Your 2 versions are": the start of the rebase toast. */
export function yourVersionsAre(n: number): string {
  return n === 1 ? 'Your version is' : `Your ${n} versions are`;
}

/** "your version" / "your 2 versions". */
export function yourVersions(n: number): string {
  return n === 1 ? 'your version' : `your ${n} versions`;
}

/** Why a linked project cannot pull or push now, from its sync state. */
export function linkProblem(state: string | undefined): string | undefined {
  if (state === 'gone') return codeText('server_project_gone');
  if (state === 'denied') return codeText('server_denied');
  return undefined;
}
