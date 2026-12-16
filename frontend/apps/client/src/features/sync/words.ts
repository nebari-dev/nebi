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
function stillHere(n: number): string {
  if (n === 0) return 'This machine and the server are in sync.';
  return `${n === 1 ? '1 version is' : `${n} versions are`} still only on this machine.`;
}

type JobResult = NonNullable<Job['result']>;
/** What a completed push did (api.PushResult). */
export type PushResult = NonNullable<JobResult['push']>;
/** What a completed pull did (api.PullResult). */
export type PullResult = NonNullable<JobResult['pull']>;

/** The result of a completed push job; empty when it reported none. */
export function pushResult(job: Pick<Job, 'result'>): PushResult {
  return job.result?.push ?? {};
}

/** The result of a completed rebase job: each moved version's old ID to its new one. */
export function rebaseResult(job: Pick<Job, 'result'>): Map<string, string> {
  const out = new Map<string, string>();
  for (const { old_id, new_id } of job.result?.rebase?.rebased ?? []) {
    if (old_id && new_id) out.set(old_id, new_id);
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
  const pushed = result.pushed ?? [];
  const n = pushed.length;
  if (result.created_project) {
    return {
      title: 'Project created on the server',
      description: `${serverName} · ${versions(n)}`,
    };
  }
  if (result.linked_project) {
    return {
      title: 'Project linked on the server',
      description: `${serverName} · ${stillHere(left)}`,
    };
  }
  if (n === 0) return { title: 'Tags pushed', description: stillHere(left) };
  const one = n === 1 ? byId.get(pushed[0]) : undefined;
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
 * The toast of a completed pull, from what the job reports it brought
 * (api.PullResult): its versions, named by `byId`, and its tag changes.
 */
export function pulledToast(
  result: PullResult | undefined,
  byId: Map<string, Named>,
): { title: string; description: string } {
  const pulled = result?.pulled ?? [];
  const tags = result?.tags?.length ?? 0;
  if (pulled.length === 0 && tags > 0) {
    return {
      title:
        tags === 1
          ? 'Tag updated from the server'
          : `${tags} tags updated from the server`,
      description: 'Versions didn’t change.',
    };
  }
  if (pulled.length === 0) {
    return {
      title: 'No new versions on the server',
      description: 'This project already has every version.',
    };
  }
  if (pulled.length === 1) {
    const one = byId.get(pulled[0]);
    return {
      title: 'New version pulled',
      description: one
        ? `${versionName(one)}. Nothing was installed.`
        : 'Nothing was installed.',
    };
  }
  return {
    title: `${pulled.length} new versions pulled`,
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
