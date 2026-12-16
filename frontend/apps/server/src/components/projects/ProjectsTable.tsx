import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@nebi/ui/components/ui/table';
import { ArrowDown, ArrowUp, ArrowUpDown } from 'lucide-react';
import type { ReactNode } from 'react';
import type { Project } from '@/api/projects';
import {
  pusherLabel,
  type SortKey,
  type SortState,
  versionLabel,
} from '@/lib/projectList';
import { formatAgo } from '@/lib/time';
import { OwnersCell } from './OwnersCell';
import { ProjectActions } from './ProjectActions';

const COLUMN_COUNT = 4;

interface ProjectsTableProps {
  /** The rows to show, already searched and sorted. */
  projects: Project[];
  /** The search, as typed, for the no-match row. */
  query: string;
  sort: SortState;
  onSort: (key: SortKey) => void;
  /** The caller's user ID, for "(you)" and "you". */
  callerId: string | undefined;
  /** Whether the caller is a server admin, who may delete any project. */
  admin: boolean;
  /** Shows skeleton rows: the first load has not answered yet. */
  loading?: boolean;
  onShare: (project: Project) => void;
  onDelete: (project: Project) => void;
}

/** A cell's two lines: the value, and a muted line under it. */
function TwoLines({ first, second }: { first: string; second?: string }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <span className="truncate text-foreground text-sm">{first}</span>
      {second ? (
        <span className="truncate text-muted-foreground text-xs">{second}</span>
      ) : null}
    </div>
  );
}

function Pulse({ className }: { className: string }) {
  return (
    <span
      aria-hidden="true"
      className={`block rounded-sm bg-muted motion-safe:animate-skeleton-pulse ${className}`}
    />
  );
}

/** The loading look: rows of muted bars in the table's own cells. */
function SkeletonRows() {
  return [0, 1, 2].map((row) => (
    <TableRow key={row} aria-hidden="true">
      <TableCell className="h-14 py-2">
        <Pulse className="h-4 w-32" />
      </TableCell>
      <TableCell className="h-14 py-2">
        <div className="flex flex-col gap-1.5">
          <Pulse className="h-4 w-48" />
          <Pulse className="h-3 w-28" />
        </div>
      </TableCell>
      <TableCell className="h-14 py-2">
        <Pulse className="h-4 w-24" />
      </TableCell>
      <TableCell className="h-14 py-1">
        <Pulse className="h-8 w-24" />
      </TableCell>
    </TableRow>
  ));
}

/**
 * The server's projects: Project, Latest version, Owners and Actions, as
 * the prototype's "Server UI (administrative, share only)" screen has them.
 * Project and Latest version sort; a row opens nothing
 * (https://github.com/nebari-dev/nebi/issues/742, assumption 42).
 */
export function ProjectsTable({
  projects,
  query,
  sort,
  onSort,
  callerId,
  admin,
  loading = false,
  onShare,
  onDelete,
}: ProjectsTableProps) {
  const header = (key: SortKey, label: string, className?: string) => {
    const active = sort.key === key;
    const Icon = active
      ? sort.dir === 'asc'
        ? ArrowUp
        : ArrowDown
      : ArrowUpDown;
    return (
      <TableHead
        className={className}
        onClick={() => onSort(key)}
        aria-sort={
          active ? (sort.dir === 'asc' ? 'ascending' : 'descending') : 'none'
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

  let body: ReactNode;
  if (loading) {
    body = <SkeletonRows />;
  } else if (projects.length === 0) {
    const trimmed = query.trim();
    body = (
      <TableRow>
        <TableCell
          colSpan={COLUMN_COUNT}
          className="h-24 text-center text-muted-foreground"
        >
          {trimmed
            ? `No server projects match “${trimmed}”.`
            : 'Nothing is shared with you on this server yet.'}
        </TableCell>
      </TableRow>
    );
  } else {
    const now = new Date();
    body = projects.map((project) => {
      const latest = project.latest_version;
      return (
        <TableRow key={project.id}>
          <TableCell className="h-14 py-2">
            <TwoLines first={project.name} />
          </TableCell>
          <TableCell className="h-14 py-2">
            <TwoLines
              first={versionLabel(latest)}
              second={`${pusherLabel(latest, callerId)} · ${formatAgo(latest.pushed_at, now)}`}
            />
          </TableCell>
          <TableCell className="h-14 py-2">
            <OwnersCell owners={project.owners} callerId={callerId} />
          </TableCell>
          <TableCell className="h-14 py-1">
            <ProjectActions
              project={project}
              canDelete={admin || project.role === 'owner'}
              onShare={onShare}
              onDelete={onDelete}
            />
          </TableCell>
        </TableRow>
      );
    });
  }

  return (
    <Table aria-busy={loading || undefined}>
      <TableHeader>
        <TableRow>
          {header('name', 'Project', 'w-[330px]')}
          {header('latest', 'Latest version')}
          <TableHead className="w-[200px]">Owners</TableHead>
          <TableHead className="w-[112px]">Actions</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>{body}</TableBody>
    </Table>
  );
}
