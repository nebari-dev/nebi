// The project page's header, as the prototype draws it
// (screens/c11-project-details-installed-selected): the breadcrumb, the
// project's name with "Install failed" when its last install failed, the
// header actions on the right (Pull, Unlink from server and Share are
// other parts' slots; Delete project is this page's), and the path with
// Copy path.
import { InstallFailedBadge } from '@nebi/ui/components/state-badges';
import { Button } from '@nebi/ui/components/ui/button';
import { Copy, Trash2 } from 'lucide-react';
import { useRef, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import type { ProjectDetail } from '@/api/types';
import { DeleteProjectDialog } from './DeleteProjectDialog';
import { copyWithToast } from './hooks';
import { ShareAction } from './slots/share/ShareAction';
import { PullAction } from './slots/sync/PullAction';
import { UnlinkAction } from './slots/sync/UnlinkAction';
import { Breadcrumb, WithTooltip } from './ui';

export function ProjectHeader({ project }: { project: ProjectDetail }) {
  const id = project.id ?? '';
  const name = project.name ?? '';
  const path = project.path ?? '';
  const [deleting, setDeleting] = useState(false);
  const navigate = useNavigate();
  const deleteButton = useRef<HTMLButtonElement>(null);
  return (
    <div className="flex flex-col gap-1.5">
      <Breadcrumb items={[['Projects', '/projects'], [name]]} />
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div className="flex min-w-0 items-center gap-2">
          <h1 className="truncate font-bold text-3xl text-foreground">
            {name}
          </h1>
          {project.state === 'install_failed' ? (
            <InstallFailedBadge
              render={
                project.job_id ? (
                  <Link to={`/jobs/${project.job_id}`} />
                ) : undefined
              }
            />
          ) : null}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <PullAction projectId={id} />
          <UnlinkAction projectId={id} />
          <ShareAction projectId={id} />
          <Button
            ref={deleteButton}
            variant="destructive"
            size="sm"
            onClick={() => setDeleting(true)}
          >
            <Trash2 aria-hidden="true" />
            Delete project
          </Button>
        </div>
      </div>
      <div className="flex items-center gap-1.5 text-muted-foreground text-sm">
        <span>Path</span>
        <span className="min-w-0 truncate text-foreground">{path}</span>
        <WithTooltip tip="Copy path">
          <Button
            variant="ghost"
            size="icon-xs"
            aria-label="Copy path"
            onClick={() =>
              void copyWithToast(
                path,
                { title: 'Path copied', description: path },
                'Couldn’t copy the path',
              )
            }
          >
            <Copy aria-hidden="true" />
          </Button>
        </WithTooltip>
      </div>
      <DeleteProjectDialog
        project={project}
        open={deleting}
        onOpenChange={setDeleting}
        onDeleted={() => navigate('/projects')}
        finalFocus={deleteButton}
      />
    </div>
  );
}
