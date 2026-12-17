// The details of the selected version (screens/c11, c12, x16): its title,
// tags with Edit tags, badges and meta line, the version toolbar, the
// install strips and banners, and the environment specification.
import { Banner } from '@nebi/ui/components/banner';
import { InstalledBadge, SyncMarker } from '@nebi/ui/components/state-badges';
import { Badge } from '@nebi/ui/components/ui/badge';
import { Button } from '@nebi/ui/components/ui/button';
import { Spinner } from '@nebi/ui/components/ui/spinner';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@nebi/ui/components/ui/tooltip';
import { VersionName } from '@nebi/ui/components/version-name';
import { formatBytes } from '@nebi/ui/lib/format-bytes';
import { shortId, versionName } from '@nebi/ui/lib/version-name';
import {
  Check,
  Copy,
  PackageMinus,
  PackagePlus,
  Plus,
  RotateCw,
  Trash2,
  TriangleAlert,
  X,
} from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { ApiError } from '@/api/errors';
import type { Job, ProjectDetail } from '@/api/types';
import { useJob } from '@/hooks/useJobs';
import { useMyServerUserId } from '@/hooks/useServer';
import { errorText } from '@/lib/errors';
import { DeleteVersionDialog } from './DeleteVersionDialog';
import { EditTagsPopover } from './EditTagsPopover';
import { EnvironmentSpec } from './EnvironmentSpec';
import {
  copyWithToast,
  useActiveInstall,
  useFailedInstall,
  useInstallVersion,
} from './hooks';
import { InstallForceDialog } from './InstallForceDialog';
import {
  deleteBlockedReason,
  fullDate,
  installFailureText,
  isBusy,
  isLinked,
  isYours,
  type PageVersion,
  packageText,
  stageText,
  syncMarker,
} from './model';
import { CompareAction } from './slots/compare/CompareAction';
import { PublishAction } from './slots/publish/PublishAction';
import { PublishedBadge } from './slots/publish/PublishedBadge';
import { PublishedTo } from './slots/publish/PublishedTo';
import { PublishResults } from './slots/publish/PublishResults';
import { PushAction } from './slots/sync/PushAction';
import { useProjectPageState } from './store';
import { UninstallDialog } from './UninstallDialog';
import { Avatar, WithTooltip } from './ui';
import { WorkingCopyBanner } from './WorkingCopyBanner';

interface VersionDetailProps {
  project: ProjectDetail;
  version: PageVersion;
  versions: PageVersion[];
  dashed: Map<string, string>;
}

const BUSY_REASON =
  'This project has a job running. Wait for it, or cancel it.';

export function VersionDetail({
  project,
  version,
  versions,
  dashed,
}: VersionDetailProps) {
  const projectId = project.id ?? '';
  const serverOnly = version.sync_state === 'server_only';
  const install = useProjectPageState((s) => s.installs[projectId]);
  const setInstall = useProjectPageState((s) => s.setInstall);
  const deleting = useProjectPageState((s) => s.deletingVersion === version.id);
  // An install of this page, or the install of a project just created
  // with install, whose version is not known yet: the newest.
  const ours =
    install &&
    (install.versionId
      ? install.versionId === version.id
      : version.id === project.latest_version_id)
      ? install
      : undefined;
  // The install running now, from this page or anywhere else.
  const active = useActiveInstall(project);
  const installing = !!active && active.versionId === version.id;
  const installJob = useJob(installing ? active.jobId : ours?.jobId);
  // The last install failed: on the version it was for, or, when no job
  // says which, on every version that is not installed.
  const failed = useFailedInstall(project, versions);
  const failedHere =
    project.state === 'install_failed' &&
    !version.installed &&
    !serverOnly &&
    (failed.versionId ? failed.versionId === version.id : true);
  const knownFailure = failedHere && !!failed.versionId;
  const done =
    !!ours &&
    !ours.dismissed &&
    installJob.data?.status === 'completed' &&
    version.installed;

  return (
    <section
      aria-label={versionName(version)}
      className="flex min-w-0 flex-1 flex-col gap-4"
    >
      <div className="flex flex-col gap-3">
        <div className="flex flex-col gap-2">
          <div className="flex min-h-7 flex-wrap items-center gap-2">
            <h2 className="font-semibold text-foreground text-xl leading-7">
              {(version.description ?? '').trim()}
            </h2>
            {(version.tags ?? []).map((tag) => (
              <DetailTag key={tag} name={tag} pending={dashed.get(tag)} />
            ))}
            {serverOnly ? null : (
              <EditTagsPopover
                projectId={projectId}
                version={version}
                versions={versions}
              />
            )}
            <PublishedBadge projectId={projectId} versionId={version.id} />
            {version.installed ? (
              <span data-tour="installed" className="inline-flex">
                <InstalledBadge />
              </span>
            ) : null}
          </div>
          <MetaLine project={project} version={version} />
        </div>
        <div
          role="toolbar"
          aria-label="Version actions"
          className="flex flex-wrap items-center gap-2"
        >
          {serverOnly || knownFailure ? null : (
            <InstallControl
              project={project}
              version={version}
              versions={versions}
              installing={installing}
            />
          )}
          {serverOnly ? null : (
            <Button
              variant="secondary"
              size="sm"
              data-tour="create-version"
              render={
                <Link
                  to={`/projects/${projectId}/versions/new?from=${version.id}`}
                />
              }
            >
              <Plus aria-hidden="true" />
              Create new version
            </Button>
          )}
          <PushAction projectId={projectId} versionId={version.id} />
          <CompareAction projectId={projectId} versionId={version.id} />
          <PublishAction projectId={projectId} versionId={version.id} />
          {serverOnly ? null : (
            <DeleteVersionControl
              project={project}
              version={version}
              versions={versions}
            />
          )}
        </div>
        <PublishResults projectId={projectId} versionId={version.id} />
        {installing ? (
          <InstallProgress
            jobId={active?.jobId}
            stage={installJob.data?.stage}
            progress={installJob.data?.progress}
          />
        ) : null}
        {done && ours ? (
          <InstallDone
            jobId={ours.jobId}
            onDismiss={() =>
              setInstall(projectId, { ...ours, dismissed: true })
            }
          />
        ) : null}
        {failedHere ? (
          <InstallFailedBanner
            project={project}
            version={version}
            known={knownFailure}
            job={failed.job}
          />
        ) : null}
        {version.installed ? <WorkingCopyBanner projectId={projectId} /> : null}
      </div>
      <hr className="border-border" />
      {deleting ? null : (
        <EnvironmentSpec
          projectId={projectId}
          projectPath={project.path ?? ''}
          version={version}
        />
      )}
    </section>
  );
}

/** A tag in the details header; a dashed one has its tooltip. */
function DetailTag({ name, pending }: { name: string; pending?: string }) {
  if (!pending) return <Badge variant="outline">{name}</Badge>;
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Badge
            variant="outline"
            tabIndex={0}
            className="border-dashed border-muted-foreground"
          />
        }
      >
        <span className="truncate">{name}</span>
        <span className="sr-only"> (differs from the server)</span>
      </TooltipTrigger>
      <TooltipContent className="max-w-80">{pending}</TooltipContent>
    </Tooltip>
  );
}

function Dot() {
  return (
    <span aria-hidden="true" className="text-muted-foreground">
      ·
    </span>
  );
}

function MetaLine({
  project,
  version,
}: {
  project: ProjectDetail;
  version: PageVersion;
}) {
  const projectId = project.id ?? '';
  const author = version.author || version.pushed_by || '';
  const me = useMyServerUserId();
  const marker = isLinked(project) ? syncMarker(version) : null;
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-muted-foreground-strong text-sm">
      <span className="flex items-center gap-1.5">
        <Avatar name={author} focusable />
        {author}
        {isYours(version, me) ? ' (you)' : null}
        {' · '}
        {fullDate(version.created_at)}
      </span>
      <Dot />
      <span className="flex items-center gap-1">
        <code className="font-mono text-xs">{shortId(version.id)}</code>
        <WithTooltip tip="Copy ID">
          <Button
            variant="ghost"
            size="icon-xs"
            aria-label="Copy ID"
            onClick={() =>
              void copyWithToast(
                version.id,
                { title: 'ID copied', description: version.id },
                'Couldn’t copy the ID',
              )
            }
          >
            <Copy aria-hidden="true" />
          </Button>
        </WithTooltip>
      </span>
      {marker ? (
        <>
          <Dot />
          <SyncMarker kind={marker} />
        </>
      ) : null}
      <PublishedTo projectId={projectId} versionId={version.id} />
    </div>
  );
}

function InstallControl({
  project,
  version,
  versions,
  installing,
}: {
  project: ProjectDetail;
  version: PageVersion;
  versions: PageVersion[];
  installing: boolean;
}) {
  const projectId = project.id ?? '';
  const installed = versions.find((v) => v.installed);
  const install = useInstallVersion(projectId, version);
  const [uninstalling, setUninstalling] = useState(false);
  const [forcing, setForcing] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const busy = isBusy(project.state);
  const size = formatBytes(project.size_bytes);
  const { reset } = install;
  // A refusal belongs to the version it was for.
  // biome-ignore lint/correctness/useExhaustiveDependencies: resets when the version changes.
  useEffect(() => reset(), [version.id]);

  const code = install.error instanceof ApiError ? install.error.code : '';
  // biome-ignore lint/correctness/useExhaustiveDependencies: opens once per refusal.
  useEffect(() => {
    if (code === 'working_copy_modified') setForcing(true);
  }, [install.error]);

  const run = (force = false) =>
    install.mutate({ versionId: version.id, force });

  if (version.installed) {
    if (project.state === 'uninstalling') {
      return (
        <Button
          variant="secondary"
          size="sm"
          loading
          loadingText="Uninstalling…"
        >
          Uninstall
        </Button>
      );
    }
    return (
      <>
        <WithTooltip disabled={busy} tip={busy ? BUSY_REASON : undefined}>
          <Button
            ref={button}
            variant="secondary"
            size="sm"
            disabled={busy}
            onClick={() => setUninstalling(true)}
          >
            <PackageMinus aria-hidden="true" />
            {size ? `Uninstall · ${size}` : 'Uninstall'}
          </Button>
        </WithTooltip>
        <UninstallDialog
          projectId={projectId}
          version={version}
          size={size}
          open={uninstalling}
          onOpenChange={setUninstalling}
          finalFocus={button}
        />
      </>
    );
  }

  if (installing) {
    return (
      <Button size="sm" loading loadingText="Installing…">
        Install
      </Button>
    );
  }

  const tip = busy ? (
    BUSY_REASON
  ) : installed ? (
    <>
      Installing this version replaces <VersionName version={installed} />. Only
      one version is installed at a time.
    </>
  ) : undefined;

  return (
    <>
      <WithTooltip disabled={busy} tip={tip}>
        <Button
          ref={button}
          size="sm"
          disabled={busy}
          loading={install.isPending}
          loadingText="Installing…"
          onClick={() => run()}
          data-tour="install"
        >
          <PackagePlus aria-hidden="true" />
          Install
        </Button>
      </WithTooltip>
      {install.error && code !== 'working_copy_modified' ? (
        <InstallRefusal error={install.error} />
      ) : null}
      <InstallForceDialog
        version={version}
        projectPath={project.path ?? ''}
        open={forcing}
        onOpenChange={(open) => {
          setForcing(open);
          if (!open) install.reset();
        }}
        onConfirm={() => {
          setForcing(false);
          run(true);
        }}
        finalFocus={button}
      />
    </>
  );
}

/** An install the API refused, under the toolbar. */
function InstallRefusal({ error }: { error: unknown }) {
  const jobIds =
    error instanceof ApiError && Array.isArray(error.details.job_ids)
      ? (error.details.job_ids as string[])
      : [];
  return (
    <Banner
      variant="destructive"
      icon={<TriangleAlert aria-hidden="true" />}
      title="Couldn’t install this version"
      description={errorText(error)}
      className="basis-full"
      action={
        jobIds[0] ? (
          <Button
            variant="outline"
            size="xs"
            render={<Link to={`/jobs/${jobIds[0]}`} />}
          >
            View job
          </Button>
        ) : undefined
      }
    />
  );
}

function DeleteVersionControl({
  project,
  version,
  versions,
}: {
  project: ProjectDetail;
  version: PageVersion;
  versions: PageVersion[];
}) {
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const reason = deleteBlockedReason(version, versions);
  const busy = isBusy(project.state);
  const label =
    version.installed && !reason
      ? 'Uninstall and delete version'
      : 'Delete version';
  const why = reason ?? (busy ? BUSY_REASON : null);
  return (
    <>
      {why ? (
        <WithTooltip disabled tip={why}>
          <Button variant="destructive" size="sm" disabled>
            <Trash2 aria-hidden="true" />
            {label}
          </Button>
        </WithTooltip>
      ) : (
        <Button
          ref={button}
          variant="destructive"
          size="sm"
          onClick={() => setOpen(true)}
        >
          <Trash2 aria-hidden="true" />
          {label}
        </Button>
      )}
      {/* Mounted while the project is busy too: an uninstall-and-delete
          makes it busy, and the dialog waits for that job. */}
      <DeleteVersionDialog
        projectId={project.id ?? ''}
        version={version}
        open={open}
        onOpenChange={setOpen}
        finalFocus={button}
        onDeleted={() => navigate(`/projects/${project.id}`, { replace: true })}
      />
    </>
  );
}

/** The strip under the toolbar while this version installs (screens/c14). */
function InstallProgress({
  jobId,
  stage,
  progress,
}: {
  jobId: string | undefined;
  stage: string | undefined;
  progress: Job['progress'];
}) {
  const current = stage === 'install' ? packageText(progress?.package) : null;
  // Only the install stage counts packages.
  const total = stage === 'install' ? (progress?.total ?? 0) : 0;
  const installed = Math.min(progress?.done ?? 0, total);
  return (
    <div
      role="status"
      className="relative flex min-h-12 items-center justify-between gap-3 overflow-hidden rounded-md bg-info py-2 pr-4 pl-4 text-info-foreground motion-safe:animate-fade-in"
    >
      <span className="flex items-center gap-2 font-medium text-sm">
        <Spinner size="sm" aria-hidden="true" />
        Installing · {stageText(stage, progress)}
      </span>
      <span className="flex min-w-0 items-center gap-4">
        {current ? (
          <span className="truncate font-mono text-xs">{current}</span>
        ) : null}
        {jobId ? (
          <Button
            variant="link"
            size="xs"
            className="text-info-foreground"
            render={<Link to={`/jobs/${jobId}`} />}
          >
            View log
          </Button>
        ) : null}
      </span>
      {total > 0 ? (
        <div
          role="progressbar"
          aria-label="Packages installed"
          aria-valuemin={0}
          aria-valuemax={total}
          aria-valuenow={installed}
          className="absolute inset-x-0 bottom-0 h-1 bg-info-foreground/20"
        >
          <div
            className="h-full origin-left bg-info-foreground motion-safe:transition-transform motion-safe:duration-(--duration-slow) motion-safe:ease-(--ease-standard)"
            style={{ transform: `scaleX(${installed / total})` }}
          />
        </div>
      ) : null}
    </div>
  );
}

/** The strip once an install of this page completed (screens/c14--after-10s). */
function InstallDone({
  jobId,
  onDismiss,
}: {
  jobId: string | undefined;
  onDismiss: () => void;
}) {
  return (
    <div
      role="status"
      className="flex min-h-12 items-center justify-between gap-3 rounded-md bg-success py-2 pr-2 pl-4 text-success-foreground motion-safe:animate-fade-in"
    >
      <span className="flex items-center gap-2 font-medium text-sm">
        <Check aria-hidden="true" className="size-4" />
        Installed · ready to use on this machine
      </span>
      <span className="flex items-center gap-2">
        {jobId ? (
          <Button
            variant="link"
            size="xs"
            className="text-success-foreground"
            render={<Link to={`/jobs/${jobId}`} />}
          >
            View log
          </Button>
        ) : null}
        <Button
          variant="ghost"
          size="icon-sm"
          className="text-success-foreground"
          aria-label="Dismiss"
          onClick={onDismiss}
        >
          <X aria-hidden="true" />
        </Button>
      </span>
    </div>
  );
}

/** "This version couldn’t install" (screens/x16-project-install-failed-sandbox). */
function InstallFailedBanner({
  project,
  version,
  known,
  job,
}: {
  project: ProjectDetail;
  version: PageVersion;
  known: boolean;
  job: Job | undefined;
}) {
  const projectId = project.id ?? '';
  const retry = useInstallVersion(projectId, version);
  const busy = isBusy(project.state);
  const jobId = job?.id ?? project.job_id;
  // The error map's words for a typed failure; pixi's own output is on
  // the job's page.
  const description = installFailureText(job);
  return (
    <Banner
      variant="destructive"
      className="motion-safe:animate-fade-in"
      icon={<TriangleAlert aria-hidden="true" />}
      title={
        known ? 'This version couldn’t install' : 'The last install failed'
      }
      description={retry.error ? errorText(retry.error) : description}
      action={
        <span className="flex items-center gap-2">
          {jobId ? (
            <Button
              variant="outline"
              size="xs"
              render={<Link to={`/jobs/${jobId}`} />}
            >
              View job
            </Button>
          ) : null}
          {known ? (
            <Button
              variant="secondary"
              size="xs"
              disabled={busy}
              loading={retry.isPending}
              onClick={() => retry.mutate({ versionId: version.id })}
            >
              <RotateCw aria-hidden="true" />
              Try again
            </Button>
          ) : null}
        </span>
      }
    />
  );
}
