import {
  Alert,
  AlertAction,
  AlertDescription,
  AlertTitle,
} from '@nebi/ui/components/ui/alert';
import { Button } from '@nebi/ui/components/ui/button';
import { Input } from '@nebi/ui/components/ui/input';
import { CircleAlert, Search } from 'lucide-react';
import { useMemo, useState } from 'react';
import { refusalMessage } from '@/api/errors';
import type { Project } from '@/api/projects';
import { useCurrentUser } from '@/auth/useCurrentUser';
import { PageHeading } from '@/components/layout/PageHeading';
import { DeleteProjectDialog } from '@/components/projects/DeleteProjectDialog';
import { ProjectsTable } from '@/components/projects/ProjectsTable';
import { ShareDialog } from '@/components/sharing/ShareDialog';
import { useAllProjects } from '@/hooks/useProjects';
import { nextSort, visibleProjects } from '@/lib/projectList';
import { useProjectListState } from '@/state/projectListContext';

/**
 * The server's projects: every project the caller can view (an admin sees
 * all), searched and sorted in the browser over every page of GET
 * /projects, with Share and delete on each row
 * (https://github.com/nebari-dev/nebi/issues/742, part 5).
 */
export default function Projects() {
  const projects = useAllProjects();
  const me = useCurrentUser();
  const { query, setQuery, sort, setSort } = useProjectListState();
  const [sharing, setSharing] = useState<Project | null>(null);
  const [deleting, setDeleting] = useState<Project | null>(null);

  const rows = useMemo(
    () => visibleProjects(projects.data ?? [], query, sort),
    [projects.data, query, sort],
  );

  // The first load failed: there is nothing to show but the refusal.
  const failedFirst = projects.isError && projects.data === undefined;
  // A refetch failed: the rows stay, with the refusal above them.
  const failedRefetch = projects.isError && projects.data !== undefined;

  return (
    <main className="flex flex-col gap-5 px-12 py-12">
      <PageHeading
        title="Server projects"
        description="This is a server-only interface: projects can be managed and shared here, but not imported or installed."
      />
      <div className="relative w-80">
        <Search
          aria-hidden="true"
          className="pointer-events-none absolute top-1/2 left-3 z-10 size-[18px] -translate-y-1/2 text-muted-foreground"
        />
        <Input
          type="search"
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          placeholder="Search server projects"
          aria-label="Search server projects"
          className="pl-9"
        />
      </div>
      {failedFirst || failedRefetch ? (
        <Alert variant="destructive">
          <CircleAlert aria-hidden="true" />
          <AlertTitle>Couldn’t load the server’s projects</AlertTitle>
          <AlertDescription>{refusalMessage(projects.error)}</AlertDescription>
          <AlertAction>
            <Button
              size="sm"
              variant="outline"
              loading={projects.isFetching}
              onClick={() => void projects.refetch()}
            >
              Try again
            </Button>
          </AlertAction>
        </Alert>
      ) : null}
      {failedFirst ? null : (
        <ProjectsTable
          projects={rows}
          query={query}
          sort={sort}
          onSort={(key) => setSort(nextSort(sort, key))}
          callerId={me.data?.id}
          admin={me.data?.admin ?? false}
          loading={projects.isPending}
          onShare={setSharing}
          onDelete={setDeleting}
        />
      )}
      {projects.isPending ? (
        <p role="status" className="sr-only">
          Loading server projects
        </p>
      ) : null}
      {sharing ? (
        <ShareDialog
          project={sharing}
          open
          onOpenChange={(open) => {
            if (!open) setSharing(null);
          }}
        />
      ) : null}
      {deleting ? (
        <DeleteProjectDialog
          project={deleting}
          open
          onOpenChange={(open) => {
            if (!open) setDeleting(null);
          }}
        />
      ) : null}
    </main>
  );
}
