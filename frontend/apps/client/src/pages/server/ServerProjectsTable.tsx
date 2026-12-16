// The server project list of the Server page, as the prototype has it:
// search, then Project, Latest version, Owners, Your role and Actions, the
// first two sortable. The rows come from this machine's copy of the
// server's list (GET /server/projects), searched by the API as the user
// types; the search and the sort last while the window is open
// (src/store/listState.ts).
import { Input } from '@nebi/ui/components/ui/input';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@nebi/ui/components/ui/table';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@nebi/ui/components/ui/tooltip';
import { ROLE_LABELS, type Role } from '@nebi/ui/lib/roles';
import { shortId } from '@nebi/ui/lib/version-name';
import { ArrowDown, ArrowUp, ArrowUpDown, Search } from 'lucide-react';
import { type ReactNode, useMemo } from 'react';
import {
  ago,
  type ServerSubject,
  subjectName,
} from '@/features/server-import/format';
import type { ServerProject } from '@/features/server-import/ImportServerProjectDialog';
import { type ServerProjectsListState, useListState } from '@/store/listState';
import { sortServerProjects } from './logic';

type SortColumn = ServerProjectsListState['sort']['column'];

interface ServerProjectsTableProps {
  projects: ServerProject[];
  /** The signed-in user's server user ID, for "(you)" and "you". */
  me?: string;
  /** The Actions cell of a row. */
  actions: (project: ServerProject) => ReactNode;
}

export function ServerProjectsTable({
  projects,
  me,
  actions,
}: ServerProjectsTableProps) {
  const { search, sort } = useListState((s) => s.serverProjects);
  const setState = useListState((s) => s.setServerProjects);
  const rows = useMemo(
    () => sortServerProjects(projects, sort),
    [projects, sort],
  );

  const head = (column: SortColumn, label: string, className?: string) => {
    const active = sort.column === column;
    const Icon = active
      ? sort.direction === 'asc'
        ? ArrowUp
        : ArrowDown
      : ArrowUpDown;
    return (
      <TableHead
        className={className}
        aria-sort={
          active
            ? sort.direction === 'asc'
              ? 'ascending'
              : 'descending'
            : 'none'
        }
        onClick={() =>
          setState({
            sort: {
              column,
              direction: active && sort.direction === 'asc' ? 'desc' : 'asc',
            },
          })
        }
      >
        <span className="flex-1">{label}</span>
        <Icon
          aria-hidden="true"
          className={
            active
              ? 'size-3.5 text-foreground'
              : 'size-3.5 text-muted-foreground'
          }
        />
      </TableHead>
    );
  };

  return (
    <>
      <div className="relative w-80">
        <Search
          aria-hidden="true"
          className="pointer-events-none absolute top-1/2 left-3 z-10 size-[18px] -translate-y-1/2 text-muted-foreground"
        />
        <Input
          type="search"
          value={search}
          onChange={(event) => setState({ search: event.target.value })}
          placeholder="Search server projects"
          aria-label="Search server projects"
          className="pl-9"
        />
      </div>
      <Table>
        <TableHeader>
          <TableRow>
            {head('name', 'Project', 'w-[330px]')}
            {head('latest', 'Latest version')}
            <TableHead className="w-[200px]">Owners</TableHead>
            <TableHead className="w-[130px]">Your role</TableHead>
            <TableHead className="w-[224px]">Actions</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map((project) => {
            const here = project.local_projects?.length ?? 0;
            return (
              <TableRow key={project.id}>
                <TableCell className="h-14 py-2">
                  <TwoLines
                    first={project.name}
                    second={here > 0 ? `On this machine (${here})` : undefined}
                  />
                </TableCell>
                <TableCell className="h-14 py-2">
                  <LatestVersion project={project} me={me} />
                </TableCell>
                <TableCell className="h-14 py-2">
                  <Owners owners={project.owners ?? []} me={me} />
                </TableCell>
                <TableCell className="h-14 py-2">
                  {project.role
                    ? ROLE_LABELS[project.role as Role]
                    : 'Not known'}
                </TableCell>
                <TableCell className="h-14 py-1">{actions(project)}</TableCell>
              </TableRow>
            );
          })}
          {rows.length === 0 ? (
            <TableRow>
              <TableCell
                colSpan={5}
                className="h-24 text-center text-muted-foreground"
              >
                {search.trim()
                  ? `No server projects match “${search}”.`
                  : 'Nothing is shared with you on this server yet.'}
              </TableCell>
            </TableRow>
          ) : null}
        </TableBody>
      </Table>
    </>
  );
}

function TwoLines({ first, second }: { first: ReactNode; second?: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <span className="truncate text-foreground text-sm">{first}</span>
      {second ? (
        <span className="truncate text-muted-foreground text-xs">{second}</span>
      ) : null}
    </div>
  );
}

function LatestVersion({
  project,
  me,
}: {
  project: ServerProject;
  me?: string;
}) {
  if (!project.latest_version_id) {
    return (
      <TwoLines
        first={<span className="text-muted-foreground">No versions yet</span>}
      />
    );
  }
  const by = project.latest_pushed_by;
  const who = me && project.latest_pushed_by_id === me ? 'you' : by;
  const when = ago(project.latest_pushed_at);
  return (
    <TwoLines
      first={
        project.latest_description?.trim() || (
          <span className="font-mono text-muted-foreground text-xs">
            {shortId(project.latest_version_id)}
          </span>
        )
      }
      second={[who, when].filter(Boolean).join(' · ')}
    />
  );
}

/** The first two owners, then "+N" with the rest in a tooltip. */
function Owners({ owners, me }: { owners: ServerSubject[]; me?: string }) {
  if (owners.length === 0)
    return <span className="text-muted-foreground">Not known</span>;
  const names = owners.map((owner) => subjectName(owner, me));
  const shown = names.slice(0, 2);
  const rest = names.slice(2);
  return (
    <span className="text-foreground text-sm">
      {shown.join(', ')}
      {rest.length > 0 ? (
        <>
          {' '}
          <Tooltip>
            <TooltipTrigger
              render={
                <span
                  // biome-ignore lint/a11y/noNoninteractiveTabindex: the tooltip of the other owners needs a keyboard stop.
                  tabIndex={0}
                  className="cursor-default underline underline-offset-2"
                />
              }
            >
              +{rest.length}
            </TooltipTrigger>
            <TooltipContent className="max-w-80">
              {rest.join(', ')}
            </TooltipContent>
          </Tooltip>
        </>
      ) : null}
    </span>
  );
}
