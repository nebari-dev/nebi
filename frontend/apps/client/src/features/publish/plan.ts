// What the publish dialog shows and what its Save does, as plain data: one
// row per registry (from GET .../publish-defaults, ordered by registry
// name), the version's publication in it (GET /projects/{id}/publications),
// and the changes a Save makes. No React here, so it is tested on its own.

import type { Schemas } from '@/api/types';

export type Registry = Schemas['api.Registry'];
export type Publication = Schemas['api.Publication'];
export type PublishTarget = Schemas['api.PublishTarget'];

/** One registry of the publish dialog. */
export interface PublishRow {
  /** The registry's ID, or pub:<publication ID> for a removed registry. */
  key: string;
  /** The registry's name, or its host once it was removed. */
  name: string;
  host: string;
  /** Null once the registry was removed: the publication can only be forgotten. */
  registryId: string | null;
  /** The version's publication in this registry, if it has one. */
  publication?: Publication;
  /** The reference the version is, or would be, published under. */
  repository: string;
  tag: string;
  /** Whether the version is published there now. */
  published: boolean;
  /** A publish or unpublish of it runs: the switch waits for it. */
  busy?: 'publishing' | 'unpublishing';
  /**
   * How a switch turned off is carried out: unpublish deletes the tag in
   * the registry; forget only drops the record here, for a registry that
   * was removed or is known not to delete.
   */
  off: 'unpublish' | 'forget';
}

/** host/repository:tag, as the dialog shows a reference. */
export function referenceOf(ref: {
  host?: string;
  repository?: string;
  tag?: string;
}): string {
  return `${ref.host ?? ''}/${ref.repository ?? ''}:${ref.tag ?? ''}`;
}

/** The publications of one version, in its project's list. */
export function publicationsOf(
  publications: readonly Publication[] | undefined,
  versionId: string,
): Publication[] {
  return (publications ?? []).filter((p) => p.version_id === versionId);
}

/** The rows of the dialog: the saved registries, then removed ones. */
export function publishRows(
  targets: readonly PublishTarget[],
  registries: readonly Registry[],
  publications: readonly Publication[],
): PublishRow[] {
  const byId = new Map(registries.map((r) => [r.id, r]));
  const rows: PublishRow[] = [];
  for (const target of targets) {
    const registry = byId.get(target.registry_id);
    if (!registry?.id) continue;
    const publication = publications.find((p) => p.registry_id === registry.id);
    rows.push({
      key: registry.id,
      name: registry.name || registry.host || '',
      host: registry.host ?? '',
      registryId: registry.id,
      publication,
      repository: target.repository ?? '',
      tag: target.tag ?? '',
      ...state(publication),
      off: registry.unpublish === 'unsupported' ? 'forget' : 'unpublish',
    });
  }
  for (const publication of publications) {
    if (publication.registry_id || !publication.id) continue;
    rows.push({
      key: `pub:${publication.id}`,
      name: publication.host ?? '',
      host: publication.host ?? '',
      registryId: null,
      publication,
      repository: publication.repository ?? '',
      tag: publication.tag ?? '',
      ...state(publication),
      off: 'forget',
    });
  }
  return rows;
}

function state(publication: Publication | undefined) {
  const status = publication?.status;
  return {
    published: status === 'published' || status === 'unpublishing',
    busy:
      status === 'publishing' || status === 'unpublishing' ? status : undefined,
  } satisfies Pick<PublishRow, 'published' | 'busy'>;
}

/** What the user set on one row. */
export interface RowChoice {
  on: boolean;
  repository: string;
  tag: string;
}

/** The choices the dialog opens with: on where the version is published. */
export function initialChoices(rows: readonly PublishRow[]) {
  return Object.fromEntries(
    rows.map((row) => [
      row.key,
      {
        on: row.busy ? row.busy === 'publishing' : row.published,
        repository: row.repository,
        tag: row.tag,
      },
    ]),
  ) as Record<string, RowChoice>;
}

/** What a Save does: one publish of every new target, then each removal. */
export interface PublishPlan {
  publish: { row: PublishRow; target: PublishTarget }[];
  remove: { row: PublishRow; publication: Publication }[];
}

export function planOf(
  rows: readonly PublishRow[],
  choices: Readonly<Record<string, RowChoice>>,
): PublishPlan {
  const plan: PublishPlan = { publish: [], remove: [] };
  for (const row of rows) {
    const choice = choices[row.key];
    if (!choice || row.busy) continue;
    if (choice.on && !row.published && row.registryId) {
      plan.publish.push({
        row,
        target: {
          registry_id: row.registryId,
          repository: choice.repository,
          tag: choice.tag,
        },
      });
    } else if (!choice.on && row.published && row.publication?.id) {
      plan.remove.push({ row, publication: row.publication });
    }
  }
  return plan;
}

export function isEmptyPlan(plan: PublishPlan): boolean {
  return plan.publish.length === 0 && plan.remove.length === 0;
}

// The grammar the prototype checks an edited reference with: a lowercase
// repository path, a colon, and an OCI tag.
const REFERENCE =
  /^([a-z0-9][a-z0-9._/-]*):([A-Za-z0-9_][A-Za-z0-9._-]{0,127})$/;

/** repository:tag as typed in the Edit field, or null when it is not one. */
export function parseRepositoryAndTag(
  text: string,
): { repository: string; tag: string } | null {
  const match = text.trim().match(REFERENCE);
  return match ? { repository: match[1], tag: match[2] } : null;
}

/** The hosts of rows, for "Published to ghcr.io, quay.io". */
export function hostsOf(rows: readonly { host: string }[]): string {
  return rows.map((r) => r.host).join(', ');
}
