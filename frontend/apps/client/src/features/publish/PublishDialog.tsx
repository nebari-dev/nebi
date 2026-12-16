// "Publish this version", as the prototype's publish dialog: the version,
// then one row per registry with the reference it is, or would be,
// published under and a switch. Switching a registry on publishes there
// (Edit changes the reference first); switching a published one off
// unpublishes it ("Will be unpublished…"). Save starts the jobs; their
// toasts say how each ended, and a failure stays on the version as the
// results banner (PublishResults). Registries come from GET /registries,
// their references from GET .../publish-defaults, the switches' states
// from GET /projects/{id}/publications.
import { Banner } from '@nebi/ui/components/banner';
import { EmptyState, ErrorState } from '@nebi/ui/components/state-blocks';
import { Button } from '@nebi/ui/components/ui/button';
import {
  DialogClose,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@nebi/ui/components/ui/dialog';
import { Input } from '@nebi/ui/components/ui/input';
import { Spinner } from '@nebi/ui/components/ui/spinner';
import { Switch } from '@nebi/ui/components/ui/switch';
import { shortId } from '@nebi/ui/lib/version-name';
import { TriangleAlert } from 'lucide-react';
import { type KeyboardEvent, useId, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import type { Version } from '@/api/types';
import { usePublishDefaults } from '@/hooks/usePublications';
import { useRegistries } from '@/hooks/useRegistries';
import { codeText, errorText } from '@/lib/errors';
import {
  PublishStepError,
  useProjectPublications,
  useSavePublishChanges,
} from './hooks';
import {
  initialChoices,
  isEmptyPlan,
  type PublishRow,
  parseRepositoryAndTag,
  planOf,
  publicationsOf,
  publishRows,
  type RowChoice,
  referenceOf,
} from './plan';
import { shortDay, useVersionSummary } from './useVersionSummary';

interface PublishDialogContentProps {
  projectId: string;
  versionId: string;
  /** Called once Save has started the changes. */
  onDone: () => void;
}

/** The dialog's content, inside a <Dialog> whose trigger opens it. */
export function PublishDialogContent(props: PublishDialogContentProps) {
  return (
    <DialogContent className="max-w-[520px]">
      <DialogHeader>
        <DialogTitle>Publish this version</DialogTitle>
      </DialogHeader>
      <PublishForm {...props} />
    </DialogContent>
  );
}

function PublishForm({
  projectId,
  versionId,
  onDone,
}: PublishDialogContentProps) {
  const { version } = useVersionSummary(projectId, versionId);
  const defaults = usePublishDefaults(projectId, versionId);
  const registries = useRegistries();
  const publications = useProjectPublications(projectId);
  const queries = [defaults, registries, publications];
  const failed = queries.find((q) => q.isError && q.data === undefined);

  if (failed) {
    return (
      <>
        {version ? <VersionCard version={version} /> : null}
        <ErrorState
          title="Couldn’t load the registries"
          description={errorText(failed.error)}
          onRetry={() => {
            for (const q of queries) if (q.isError) void q.refetch();
          }}
          retrying={queries.some((q) => q.isFetching)}
        />
        <DialogFooter>
          <DialogClose render={<Button variant="secondary" />}>
            Cancel
          </DialogClose>
        </DialogFooter>
      </>
    );
  }
  if (!defaults.data || !registries.data || !publications.data || !version) {
    return (
      <div className="flex justify-center py-6 text-muted-foreground">
        <Spinner size="lg" label="Loading the registries" />
      </div>
    );
  }
  const rows = publishRows(
    defaults.data.targets ?? [],
    registries.data.registries ?? [],
    publicationsOf(
      publications.data.publications,
      defaults.data.version_id ?? versionId,
    ),
  );
  return (
    <Rows projectId={projectId} version={version} rows={rows} onDone={onDone} />
  );
}

/** The version the dialog publishes: description, author · day, short ID. */
function VersionCard({ version }: { version: Version }) {
  return (
    <ul className="divide-y divide-border rounded-md border border-border">
      <li className="flex items-center gap-3 px-3 py-2.5">
        <span className="min-w-0 flex-1 truncate font-medium text-foreground text-sm">
          {version.description}
        </span>
        <span className="shrink-0 text-muted-foreground text-xs">
          {[version.author, shortDay(version.created_at)]
            .filter(Boolean)
            .join(' · ')}
        </span>
        <code className="shrink-0 font-mono text-muted-foreground text-xs">
          {shortId(version.id ?? '')}
        </code>
      </li>
    </ul>
  );
}

function Rows({
  projectId,
  version,
  rows,
  onDone,
}: {
  projectId: string;
  version: Version;
  rows: PublishRow[];
  onDone: () => void;
}) {
  const [choices, setChoices] = useState(() => initialChoices(rows));
  const [editing, setEditing] = useState<string | null>(null);
  const save = useSavePublishChanges(projectId);
  const fallback = useMemo(() => initialChoices(rows), [rows]);
  const choiceOf = (row: PublishRow): RowChoice =>
    choices[row.key] ?? fallback[row.key];
  const update = (key: string, patch: Partial<RowChoice>) => {
    save.reset();
    setChoices((all) => ({
      ...all,
      [key]: { ...(all[key] ?? fallback[key]), ...patch },
    }));
  };
  const plan = planOf(rows, { ...fallback, ...choices });
  const stepError =
    save.error instanceof PublishStepError ? save.error : undefined;
  const rowError = stepError?.rowKey;
  const generalError =
    save.error && !rowError ? (stepError?.cause ?? save.error) : undefined;

  return (
    <>
      <VersionCard version={version} />
      {rows.length === 0 ? (
        <EmptyState
          className="mt-2"
          title="No registries yet"
          description="Add a registry to publish versions to it."
          actions={
            <Button variant="secondary" render={<Link to="/registries" />}>
              Go to Registries
            </Button>
          }
        />
      ) : (
        <ul className="flex flex-col divide-y divide-border">
          {rows.map((row) => (
            <RegistryRow
              key={row.key}
              row={row}
              choice={choiceOf(row)}
              editing={editing === row.key}
              error={rowError === row.key ? stepError?.cause : undefined}
              onEdit={() => setEditing(row.key)}
              onEdited={(ref) => {
                if (ref) update(row.key, ref);
                setEditing(null);
              }}
              onToggle={(on) => update(row.key, { on })}
            />
          ))}
        </ul>
      )}
      {generalError ? (
        <Banner
          variant="destructive"
          icon={<TriangleAlert aria-hidden="true" />}
          title="Nothing was published"
          description={errorText(generalError)}
        />
      ) : null}
      <DialogFooter>
        <DialogClose render={<Button variant="secondary" />}>
          Cancel
        </DialogClose>
        <Button
          disabled={isEmptyPlan(plan)}
          loading={save.isPending}
          onClick={() =>
            save.mutate({ version, plan }, { onSuccess: () => onDone() })
          }
        >
          Save
        </Button>
      </DialogFooter>
    </>
  );
}

function RegistryRow({
  row,
  choice,
  editing,
  error,
  onEdit,
  onEdited,
  onToggle,
}: {
  row: PublishRow;
  choice: RowChoice;
  editing: boolean;
  error: unknown;
  onEdit: () => void;
  onEdited: (ref: { repository: string; tag: string } | null) => void;
  onToggle: (on: boolean) => void;
}) {
  const labelId = useId();
  const switchedOff = row.published && !row.busy && !choice.on;
  const failure = row.publication?.error_code
    ? codeText(row.publication.error_code, row.publication.error)
    : undefined;
  return (
    <li className="flex items-center justify-between gap-4 py-3">
      <div className="flex min-w-0 flex-col gap-1">
        <span id={labelId} className="font-medium text-foreground text-sm">
          {row.name}
        </span>
        {editing ? (
          <ReferenceEditor row={row} choice={choice} onDone={onEdited} />
        ) : (
          <span className="flex min-w-0 items-center gap-3">
            <code className="min-w-0 break-all font-mono text-muted-foreground text-xs">
              {referenceOf({
                host: row.host,
                repository: choice.repository,
                tag: choice.tag,
              })}
            </code>
            {choice.on && !row.published && !row.busy ? (
              <Button
                variant="link"
                size="xs"
                className="h-auto px-0"
                onClick={onEdit}
                aria-label={`Edit the reference in ${row.name}`}
              >
                Edit
              </Button>
            ) : null}
          </span>
        )}
        {switchedOff && row.off === 'unpublish' ? (
          <p className="text-destructive-foreground text-xs">
            Will be unpublished. Pulls of this tag will stop working.
          </p>
        ) : null}
        {switchedOff && row.off === 'forget' ? (
          <p className="text-muted-foreground-strong text-xs">
            {row.registryId
              ? 'This registry doesn’t delete published content. Saving forgets the publication here; the tag stays in the registry.'
              : 'This registry was removed, so saving only forgets the publication here. The tag stays in the registry.'}
          </p>
        ) : null}
        {row.busy ? (
          <p className="flex items-center gap-1.5 text-muted-foreground text-xs">
            <Spinner
              size="xs"
              className="size-3"
              aria-hidden="true"
              role="presentation"
            />
            {row.busy === 'publishing' ? 'Publishing…' : 'Unpublishing…'}
          </p>
        ) : null}
        {!row.busy && failure && !error ? (
          <p className="text-destructive-foreground text-xs">
            {row.publication?.status === 'failed'
              ? `The last publish failed: ${failure}`
              : `The last attempt failed: ${failure}`}
          </p>
        ) : null}
        {error ? (
          <p className="text-destructive-foreground text-xs">
            {errorText(error)}
          </p>
        ) : null}
      </div>
      <Switch
        aria-labelledby={labelId}
        checked={choice.on}
        disabled={!!row.busy}
        onCheckedChange={(on) => onToggle(on)}
      />
    </li>
  );
}

/** Edit: the reference as repository:tag after the registry's fixed host. */
function ReferenceEditor({
  row,
  choice,
  onDone,
}: {
  row: PublishRow;
  choice: RowChoice;
  onDone: (ref: { repository: string; tag: string } | null) => void;
}) {
  const [text, setText] = useState(`${choice.repository}:${choice.tag}`);
  const parsed = parseRepositoryAndTag(text);
  const hintId = useId();
  const commit = () => onDone(parsed);
  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === 'Enter') {
      event.preventDefault();
      commit();
    }
    if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      onDone(null);
    }
  };
  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-center gap-1">
        <span className="font-mono text-muted-foreground text-xs">
          {row.host}/
        </span>
        <Input
          autoFocus
          value={text}
          onChange={(event) => setText(event.target.value)}
          onBlur={commit}
          onKeyDown={onKeyDown}
          aria-label="Repository and tag"
          aria-invalid={!parsed}
          aria-describedby={parsed ? undefined : hintId}
          className="h-7 w-64 font-mono text-xs"
          spellCheck={false}
        />
      </div>
      {parsed ? null : (
        <p id={hintId} className="text-destructive-foreground text-xs">
          {`Use repository:tag, e.g. ${row.repository}:${row.tag}.`}
        </p>
      )}
    </div>
  );
}
