// The Projects page (/projects): part 2 of
// https://github.com/nebari-dev/nebi/issues/740, with the search and sort
// of https://github.com/nebari-dev/nebi/issues/745. The prototype's
// projects list: the heading and the New project split button, the search
// box, and the table of every local project with its six sortable columns
// and a menu per row; "No projects yet" with its calls to action when
// there is none. Search and sort run in the browser over GET /projects and
// last while the window is open (the shared list store).

import { TableSkeleton } from '@nebi/ui/components/loading-skeletons';
import { EmptyState } from '@nebi/ui/components/state-blocks';
import { Button } from '@nebi/ui/components/ui/button';
import { Input } from '@nebi/ui/components/ui/input';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@nebi/ui/components/ui/table';
import { ArrowDown, ArrowUp, ArrowUpDown, Plus, Search } from 'lucide-react';
import { useMemo } from 'react';
import { Link } from 'react-router-dom';
import type { ProjectSummary } from '@/api/types';
import { ListPage, PageHeading } from '@/components/layout/PageHeading';
import { QueryState } from '@/components/QueryState';
import { useDialogTarget } from '@/hooks/useDialogTarget';
import { useProjects } from '@/hooks/useProjects';
import { useServerStatus } from '@/hooks/useServer';
import { DeleteProjectDialog } from '../project-detail/DeleteProjectDialog';
import { useProjectsListState } from './hooks';
import { type SortColumn, visibleProjects, withKeptInstall } from './listModel';
import { NewProjectButton } from './NewProjectButton';
import { ProjectRow } from './ProjectRow';
import { ImportFromRegistryButton } from './slots/registry/ImportFromRegistryButton';
import { useProjectsListPageState } from './store';
import { RowUninstallDialog } from './UninstallDialog';

const heading = (
  <PageHeading
    title="Projects"
    description="Projects you’ve created or imported onto this machine"
  />
);

export function Component() {
  const projects = useProjects();
  // As in the prototype, the New project button joins the heading once
  // there is a project; with none, the empty state offers it.
  const any = !!projects.data?.projects?.length;
  return (
    <ListPage>
      {any ? (
        <div className="flex items-center justify-between gap-4">
          {heading}
          <NewProjectButton />
        </div>
      ) : (
        heading
      )}
      <QueryState
        query={projects}
        what="the projects"
        loading={
          <TableSkeleton
            label="Loading the projects"
            columns={COLUMNS}
            search
          />
        }
      >
        {(data) =>
          data.projects?.length ? (
            <ProjectsList projects={data.projects} />
          ) : (
            <NoProjects />
          )
        }
      </QueryState>
    </ListPage>
  );
}

const COLUMNS: { column: SortColumn; label: string; className?: string }[] = [
  { column: 'name', label: 'Project name', className: 'w-[220px]' },
  { column: 'installedVersion', label: 'Installed version' },
  { column: 'environment', label: 'Environment', className: 'w-[180px]' },
  { column: 'size', label: 'Installed size', className: 'w-[130px]' },
  // 40px narrower than the prototype's, for the row menu's column.
  { column: 'serverProject', label: 'Server project', className: 'w-[200px]' },
  { column: 'serverStatus', label: 'Server status', className: 'w-[204px]' },
];

function ProjectsList({ projects: listed }: { projects: ProjectSummary[] }) {
  const { search, sort, setSearch, sortBy } = useProjectsListState();
  // A row installing from the list keeps the version it had (x03).
  const kept = useProjectsListPageState((s) => s.kept);
  const projects = useMemo(
    () =>
      listed.map((project) => withKeptInstall(project, kept[project.id ?? ''])),
    [listed, kept],
  );
  const rows = useMemo(
    () => visibleProjects(projects, search, sort),
    [projects, search, sort],
  );
  // The dialogs follow the row's project as the list refetches, and keep
  // the last of it while they close, when the row may be gone.
  const uninstalling = useDialogTarget<ProjectSummary>();
  const deleting = useDialogTarget<ProjectSummary>();
  const current = (target: ProjectSummary | undefined) =>
    projects.find((project) => project.id === target?.id) ?? target;
  const uninstallProject = current(uninstalling.target);
  const deleteProject = current(deleting.target);

  return (
    <>
      <div className="relative w-80">
        <Search
          className="pointer-events-none absolute top-1/2 left-3 z-10 size-[18px] -translate-y-1/2 text-muted-foreground"
          aria-hidden="true"
        />
        <Input
          type="search"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
          placeholder="Search projects"
          aria-label="Search projects"
          className="pl-9"
        />
      </div>
      <Table>
        <TableHeader>
          <TableRow>
            {COLUMNS.map(({ column, label, className }) => {
              const active = sort.column === column;
              const Icon = active
                ? sort.direction === 'asc'
                  ? ArrowUp
                  : ArrowDown
                : ArrowUpDown;
              return (
                <TableHead
                  key={column}
                  className={className}
                  onClick={() => sortBy(column)}
                  aria-sort={
                    active
                      ? sort.direction === 'asc'
                        ? 'ascending'
                        : 'descending'
                      : 'none'
                  }
                >
                  <span className="flex-1">{label}</span>
                  <Icon
                    className={
                      active
                        ? 'size-3.5 text-foreground'
                        : 'size-3.5 text-muted-foreground'
                    }
                    aria-hidden="true"
                  />
                </TableHead>
              );
            })}
            <TableHead className="w-10 px-0">
              <span className="sr-only">Actions</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map((project) => (
            <ProjectRow
              key={project.id}
              project={project}
              onUninstall={uninstalling.show}
              onDelete={deleting.show}
            />
          ))}
          {rows.length === 0 ? (
            <TableRow>
              <TableCell
                colSpan={COLUMNS.length + 1}
                className="h-24 text-center text-muted-foreground"
              >
                No projects match “{search}”.
              </TableCell>
            </TableRow>
          ) : null}
        </TableBody>
      </Table>
      {uninstallProject ? (
        <RowUninstallDialog
          key={uninstallProject.id}
          project={uninstallProject}
          open={uninstalling.open}
          onOpenChange={uninstalling.onOpenChange}
          onClosed={uninstalling.clear}
        />
      ) : null}
      {deleteProject ? (
        <DeleteProjectDialog
          key={deleteProject.id}
          project={deleteProject}
          open={deleting.open}
          onOpenChange={deleting.onOpenChange}
          onClosed={deleting.clear}
        />
      ) : null}
    </>
  );
}

function NoProjects() {
  const server = useServerStatus();
  const connected = !!server.data?.connection;
  return (
    <EmptyState
      title="No projects yet"
      description={
        connected
          ? 'Create one locally, or import one from your server or a registry.'
          : 'Create a project locally, or bring one in from your team’s server or a registry.'
      }
      actions={
        <>
          <Button render={<Link to="/projects/new" />}>
            <Plus aria-hidden="true" />
            New project
          </Button>
          {connected ? (
            <>
              <Button variant="secondary" render={<Link to="/server" />}>
                Import from server
              </Button>
              <ImportFromRegistryButton />
            </>
          ) : (
            <>
              <Button
                variant="secondary"
                render={<Link to="/server?dialog=connect" />}
              >
                Connect to server
              </Button>
              <Button variant="secondary" render={<Link to="/registries" />}>
                Add a registry
              </Button>
            </>
          )}
        </>
      }
    />
  );
}
