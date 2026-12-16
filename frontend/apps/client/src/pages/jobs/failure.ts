// A failed job's error_details in words (assumption 21 of
// https://github.com/nebari-dev/nebi/issues/740): the sentence is the
// error map's (jobErrorText), and these are the lines under it, one per
// fact the details carry. The details of each code are documented on the
// Go types of internal/client/api (sync.go, projects.go, jobs.go); a code
// with no details here gets no lines.

import { versionIdName, versionName } from '@nebi/ui/lib/version-name';
import type { Job } from '@/api/types';

type Details = Record<string, unknown>;

const list = (value: unknown): unknown[] => (Array.isArray(value) ? value : []);
const text = (value: unknown): string =>
  typeof value === 'string' ? value : '';
const count = (value: unknown): number =>
  typeof value === 'number' && Number.isFinite(value) ? value : 0;
const plural = (n: number, one: string, many: string) =>
  `${n} ${n === 1 ? one : many}`;

function missingVersions(details: Details): string[] {
  const missing = list(details.missing)
    .map((v) => v as Details)
    .filter((v) => text(v.id));
  const total = Math.max(count(details.missing_count), missing.length);
  const host = text(details.host) || 'the server';
  if (total === 0) return [];
  return [
    `${host} has ${plural(total, 'version', 'versions')} this machine doesn’t have${missing.length ? ':' : '.'}`,
    ...missing.map((v) => {
      const name = versionName({
        id: text(v.id),
        description: text(v.description),
      });
      const by = text(v.pushed_by);
      return by ? `${name}, pushed by ${by}` : name;
    }),
  ];
}

const REJECTED_REASONS: Record<string, string> = {
  id_mismatch: 'Its ID doesn’t match its files.',
  invalid_files: 'Its pixi.toml doesn’t parse, or its pixi.lock is empty.',
  creation_time:
    'It is dated later than the server’s clock. Correct this machine’s clock, then keep your versions on top of the server’s again.',
  conflicting_version: 'The server has a different version with the same ID.',
};

const DETAILS: Record<string, (details: Details) => string[]> = {
  not_latest: missingVersions,
  diverged: (details) => {
    const unpushed = count(details.unpushed);
    return [
      ...(unpushed
        ? [
            `${plural(unpushed, 'version', 'versions')} here ${unpushed === 1 ? 'isn’t' : 'aren’t'} on the server.`,
          ]
        : []),
      ...missingVersions(details),
    ];
  },
  tag_conflict: (details) =>
    list(details.tags).map((t) => {
      const tag = t as Details;
      const here = text(tag.version_id);
      const there = text(tag.server_version_id);
      return `${text(tag.name)}: here on ${here ? versionIdName(here) : '(no version)'}, on the server on ${there ? versionIdName(there) : '(no version)'}`;
    }),
  version_rejected: (details) => {
    const id = text(details.version_id);
    const host = text(details.host);
    const reason = REJECTED_REASONS[text(details.reason)];
    const serverTime = text(details.server_time);
    return [
      ...(id ? [`Version ${versionIdName(id)}`] : []),
      ...(reason ? [reason] : []),
      ...(host ? [`Refused by ${host}.`] : []),
      ...(serverTime ? [`The server’s clock said ${serverTime}.`] : []),
    ];
  },
  version_published: (details) =>
    list(details.publications).map((p) => {
      const pub = p as Details;
      return `Published at ${text(pub.host)}/${text(pub.repository)}:${text(pub.tag)}`;
    }),
  working_copy_modified: (details) => {
    const files = list(details.files).map(text).filter(Boolean);
    return files.length ? [`Changed: ${files.join(', ')}`] : [];
  },
  version_server_only: (details) => {
    const id = text(details.version_id);
    return id ? [`Version ${versionIdName(id)}`] : [];
  },
  project_busy: (details) => {
    const ids = list(details.job_ids).map(text).filter(Boolean);
    return ids.length
      ? [`Running: ${plural(ids.length, 'job', 'jobs')} of this project`]
      : [];
  },
};

/** The lines that say what a failed job's error_details hold. */
export function failureDetails(
  job: Pick<Job, 'error_code' | 'error_details'>,
): string[] {
  const describe = job.error_code ? DETAILS[job.error_code] : undefined;
  if (!describe || !job.error_details) return [];
  return describe(job.error_details as Details);
}
