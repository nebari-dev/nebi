// One row of the projects list: the project's name (a link to it), the
// installed version, the Environment actions, the size, the server
// project and the server status, as the prototype has them, then the
// row's menu. A click elsewhere on the row opens the project, as in the
// prototype.

import { Menu as MenuPrimitive } from '@base-ui/react/menu';
import {
  InstallFailedBadge,
  NeedsAttention,
} from '@nebi/ui/components/state-badges';
import { Badge } from '@nebi/ui/components/ui/badge';
import { Button } from '@nebi/ui/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuPortal,
} from '@nebi/ui/components/ui/dropdown-menu';
import { TableCell, TableRow } from '@nebi/ui/components/ui/table';
import { toast } from '@nebi/ui/components/ui/toast';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@nebi/ui/components/ui/tooltip';
import { VersionName } from '@nebi/ui/components/version-name';
import { formatBytes } from '@nebi/ui/lib/format-bytes';
import { Ellipsis, FolderOpen, Trash2, TriangleAlert } from 'lucide-react';
import type { MouseEvent, ReactNode } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import type { ProjectSummary } from '@/api/types';
import { usePrefetchProject } from '@/hooks/usePrefetchProject';
import { errorText } from '@/lib/errors';
import { useInstallFromList } from './hooks';
import {
  attentionReason,
  installedSize,
  installedVersion,
  serverProjectName,
  versionText,
} from './listModel';

interface ProjectRowProps {
  project: ProjectSummary;
  onUninstall: (project: ProjectSummary) => void;
  onDelete: (project: ProjectSummary) => void;
}

// The prototype's empty cell. Written as an escape: the repository keeps
// the em dash character out of its sources.
export const EMPTY = '\u2014';
const dash = <span className="text-muted-foreground">{EMPTY}</span>;

export function ProjectRow({
  project,
  onUninstall,
  onDelete,
}: ProjectRowProps) {
  const navigate = useNavigate();
  const id = project.id ?? '';
  const { onFocus, ...pointer } = usePrefetchProject({
    projectId: id,
    versionId: project.installed_version_id ?? project.latest_version_id,
  });
  const name = project.name ?? '';
  const installed = installedVersion(project);
  const size = formatBytes(installedSize(project));
  const serverName = serverProjectName(project);
  const reason = attentionReason(project);

  const openOnRowClick = (event: MouseEvent<HTMLTableRowElement>) => {
    const target = event.target as Element;
    if (
      target.closest(
        'a, button, input, [role="menuitem"], [role="menu"], [data-slot="badge"]',
      )
    ) {
      return;
    }
    if (!event.currentTarget.contains(target)) return;
    if (window.getSelection()?.toString()) return;
    navigate(`/projects/${id}`);
  };

  return (
    <TableRow className="cursor-pointer" onClick={openOnRowClick} {...pointer}>
      <TableCell className="h-10 py-2">
        <Link
          to={`/projects/${id}`}
          onFocus={onFocus}
          className="underline-offset-4 hover:underline focus-visible:underline"
        >
          {name}
        </Link>
      </TableCell>
      <TableCell className="h-10 max-w-0 py-2">
        {installed ? (
          <span className="flex min-w-0 items-center gap-2">
            <span className="truncate" title={versionText(installed)}>
              {versionText(installed)}
            </span>
            {installed.tags?.[0] ? (
              <Badge variant="secondary" className="shrink-0">
                {installed.tags[0]}
              </Badge>
            ) : null}
          </span>
        ) : (
          dash
        )}
      </TableCell>
      <TableCell className="h-10 py-2">
        <EnvironmentCell project={project} onUninstall={onUninstall} />
      </TableCell>
      <TableCell className="h-10 py-2">{size ?? dash}</TableCell>
      <TableCell className="h-10 py-2">{serverName ?? dash}</TableCell>
      <TableCell className="h-10 py-2">
        {reason ? <NeedsAttention reason={reason} /> : null}
      </TableCell>
      <TableCell className="h-10 w-10 px-0 py-2 text-center">
        <RowMenu project={project} onDelete={onDelete} />
      </TableCell>
    </TableRow>
  );
}

/**
 * The Environment cell, by the project's state: Uninstall, Install latest
 * (offer_install_latest, with what it installs and replaces in its
 * tooltip), Install, Install failed with Install, or the running job.
 */
function EnvironmentCell({
  project,
  onUninstall,
}: {
  project: ProjectSummary;
  onUninstall: (project: ProjectSummary) => void;
}) {
  const install = useInstallFromList(project);
  const name = project.name ?? '';
  const start = (versionId?: string) =>
    install.mutate(versionId, {
      onError: (error) =>
        toast.add({
          type: 'error',
          title: `Couldn’t install ${name}`,
          description: errorText(error),
        }),
    });

  switch (project.state) {
    case 'installed': {
      const latest = project.latest_version;
      const installed = project.installed_version;
      if (project.offer_install_latest && latest?.id) {
        const latestId = latest.id;
        return (
          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  size="xs"
                  loading={install.isPending}
                  loadingText="Installing…"
                  onClick={() => start(latestId)}
                />
              }
            >
              Install latest
            </TooltipTrigger>
            <TooltipContent side="bottom">
              Installs{' '}
              <VersionName
                version={{ id: latestId, description: latest.description }}
              />
              {installed?.id ? (
                <>
                  . Replaces{' '}
                  <VersionName
                    version={{
                      id: installed.id,
                      description: installed.description,
                    }}
                  />{' '}
                  on disk.
                </>
              ) : (
                '.'
              )}
            </TooltipContent>
          </Tooltip>
        );
      }
      return (
        <Button
          variant="secondary"
          size="xs"
          onClick={() => onUninstall(project)}
        >
          Uninstall
        </Button>
      );
    }
    case 'installing':
      return <Running label="Installing…" />;
    case 'uninstalling':
      return <Running label="Uninstalling…" variant="secondary" />;
    case 'creating':
      return <Running label="Creating…" variant="secondary" />;
    case 'lock_failed':
      return <FailedBadge jobId={project.job_id}>Create failed</FailedBadge>;
    default: {
      const failed = project.state === 'install_failed';
      return (
        <span className="flex items-center gap-1.5">
          {failed ? (
            <InstallFailedBadge
              render={
                project.job_id ? (
                  <Link to={`/jobs/${project.job_id}`} />
                ) : undefined
              }
            />
          ) : null}
          <Button
            size="xs"
            loading={install.isPending}
            loadingText="Installing…"
            onClick={() => start(undefined)}
          >
            Install
          </Button>
        </span>
      );
    }
  }
}

/** A job of the row runs: its control, disabled, with a spinner. */
function Running({ label, variant }: { label: string; variant?: 'secondary' }) {
  return (
    <Button size="xs" variant={variant} loading loadingText={label}>
      {label}
    </Button>
  );
}

/**
 * A project whose create failed (state lock_failed): it has no version to
 * install. The prototype has no such row; it is the Install failed badge's
 * look, linked to the job while the process keeps it.
 */
function FailedBadge({
  jobId,
  children,
}: {
  jobId: string | null | undefined;
  children: ReactNode;
}) {
  return (
    <Badge
      variant="destructive"
      render={jobId ? <Link to={`/jobs/${jobId}`} /> : undefined}
    >
      <TriangleAlert aria-hidden="true" />
      {children}
    </Badge>
  );
}

/** The row's menu: open the project, and delete it. */
function RowMenu({
  project,
  onDelete,
}: {
  project: ProjectSummary;
  onDelete: (project: ProjectSummary) => void;
}) {
  const name = project.name ?? '';
  return (
    <DropdownMenu modal={false}>
      <MenuPrimitive.Trigger
        render={
          <Button
            variant="ghost"
            size="icon-xs"
            aria-label={`More actions for ${name}`}
          />
        }
      >
        <Ellipsis aria-hidden="true" />
      </MenuPrimitive.Trigger>
      <DropdownMenuPortal>
        <DropdownMenuContent align="end" className="min-w-48">
          <DropdownMenuItem render={<Link to={`/projects/${project.id}`} />}>
            <FolderOpen aria-hidden="true" />
            Open project
          </DropdownMenuItem>
          <DropdownMenuItem
            variant="destructive"
            onClick={() => onDelete(project)}
          >
            <Trash2 aria-hidden="true" />
            Delete project…
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenuPortal>
    </DropdownMenu>
  );
}
