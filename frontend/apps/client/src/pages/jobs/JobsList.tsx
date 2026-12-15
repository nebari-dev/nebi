// The Jobs page (/jobs): every job the serving process keeps, newest
// first, filtered by status, type and project on the server (GET /jobs)
// and searched in the browser over the loaded pages. More pages load as
// the end of the list scrolls into view (assumption 44 of
// https://github.com/nebari-dev/nebi/issues/740). The search, the filters
// and the sort last while the window is open (assumption 24).

import { JobStatusBadge } from '@nebi/ui/components/state-badges';
import { ErrorState, LoadingState } from '@nebi/ui/components/state-blocks';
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
import { JOB_STATUS_LABELS, type JobStatus } from '@nebi/ui/lib/job-status';
import { cn } from '@nebi/ui/lib/utils';
import { ArrowDown, ArrowUp, RefreshCw, Search } from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import type { Job, JobType } from '@/api/types';
import { ListPage, PageHeading } from '@/components/layout/PageHeading';
import { useProjects } from '@/hooks/useProjects';
import { errorText } from '@/lib/errors';
import { JOB_TYPE_LABELS, jobTypeLabel } from '@/lib/jobs';
import { useListState } from '@/store/listState';
import { ALL, FilterMenu, type FilterOption } from './FilterMenu';
import {
  EMPTY,
  jobDuration,
  jobProjectName,
  listedStart,
  relativeTime,
} from './format';
import { type JobPagesQuery, useJobPages, useNow } from './hooks';
import { JobTitle } from './JobTitle';

const STATUS_OPTIONS: FilterOption[] = (
  Object.keys(JOB_STATUS_LABELS) as JobStatus[]
).map((status) => ({ value: status, label: JOB_STATUS_LABELS[status] }));

// The job types come from the API's spec: JOB_TYPE_LABELS has one entry
// for every type the generated types list (assumption 7).
const TYPE_OPTIONS: FilterOption[] = (Object.keys(JOB_TYPE_LABELS) as JobType[])
  .map((type) => ({ value: type, label: JOB_TYPE_LABELS[type] }))
  .sort((a, b) => a.label.localeCompare(b.label));

export function Component() {
  const filters = useListState((s) => s.jobs);
  const setFilters = useListState((s) => s.setJobs);
  const status = filters.status[0] ?? ALL;
  const type = filters.type[0] ?? ALL;
  const projectId = filters.projectId ?? ALL;
  const newestFirst = filters.sort === 'newest';

  const query: JobPagesQuery = {
    sort: filters.sort,
    ...(status !== ALL ? { status } : {}),
    ...(type !== ALL ? { type } : {}),
    ...(projectId !== ALL ? { project_id: projectId } : {}),
  };
  const pages = useJobPages(query);
  const projects = useProjects();
  const [refreshing, setRefreshing] = useState(false);

  const loaded = useMemo(
    () => pages.data?.pages.flatMap((page) => page.jobs ?? []) ?? [],
    [pages.data],
  );
  const search = filters.search.trim().toLowerCase();
  const shown = useMemo(
    () =>
      search
        ? loaded.filter(
            (job) =>
              jobTypeLabel(job.type).toLowerCase().includes(search) ||
              jobProjectName(job).toLowerCase().includes(search),
          )
        : loaded,
    [loaded, search],
  );
  const filtered =
    search !== '' || status !== ALL || type !== ALL || projectId !== ALL;
  // Durations of running jobs and "Just now" move on each second.
  const now = useNow();

  const projectOptions: FilterOption[] = (projects.data?.projects ?? []).map(
    (p) => ({ value: p.id ?? '', label: p.name ?? '' }),
  );

  const refresh = async () => {
    setRefreshing(true);
    try {
      await Promise.all([pages.refetch(), projects.refetch()]);
    } finally {
      setRefreshing(false);
    }
  };

  const clearFilters = () =>
    setFilters({ search: '', status: [], type: [], projectId: null });

  return (
    <ListPage>
      <div className="flex items-center justify-between gap-4">
        <PageHeading
          title="Jobs"
          description="Background tasks running on this machine"
        />
        <Button
          variant="secondary"
          onClick={() => void refresh()}
          disabled={refreshing}
        >
          <RefreshCw
            aria-hidden="true"
            className={cn(refreshing && 'motion-safe:animate-spin')}
          />
          Refresh
        </Button>
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <div className="relative w-80">
          <Search
            className="pointer-events-none absolute top-1/2 left-3 z-10 size-[18px] -translate-y-1/2 text-muted-foreground"
            aria-hidden="true"
          />
          <Input
            type="search"
            value={filters.search}
            onChange={(event) => setFilters({ search: event.target.value })}
            placeholder="Search jobs"
            aria-label="Search jobs"
            className="pl-9"
          />
        </div>
        <FilterMenu
          label="Status"
          value={status}
          options={STATUS_OPTIONS}
          onChange={(v) => setFilters({ status: v === ALL ? [] : [v] })}
        />
        <FilterMenu
          label="Job type"
          value={type}
          options={TYPE_OPTIONS}
          allLabel="All job types"
          onChange={(v) => setFilters({ type: v === ALL ? [] : [v] })}
        />
        <FilterMenu
          label="Project"
          value={projectId}
          options={projectOptions}
          searchable
          onChange={(v) => setFilters({ projectId: v === ALL ? null : v })}
        />
      </div>
      {pages.data === undefined ? (
        pages.isError ? (
          <ErrorState
            title="Couldn’t load the jobs"
            description={errorText(pages.error)}
            onRetry={() => void pages.refetch()}
            retrying={pages.isFetching}
          />
        ) : (
          <LoadingState label="Loading the jobs" />
        )
      ) : (
        <>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Job</TableHead>
                <TableHead className="w-[340px]">Project</TableHead>
                <TableHead className="w-[180px]">Status</TableHead>
                <TableHead
                  className="w-[180px]"
                  aria-sort={newestFirst ? 'descending' : 'ascending'}
                  onClick={() =>
                    setFilters({ sort: newestFirst ? 'oldest' : 'newest' })
                  }
                >
                  <span className="flex-1">Started</span>
                  {newestFirst ? (
                    <ArrowDown className="size-3.5" aria-hidden="true" />
                  ) : (
                    <ArrowUp className="size-3.5" aria-hidden="true" />
                  )}
                </TableHead>
                <TableHead className="w-[160px]">Duration</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {shown.map((job) => (
                <JobRow key={job.id} job={job} now={now} />
              ))}
              {shown.length === 0 && !pages.hasNextPage ? (
                <TableRow>
                  <TableCell
                    colSpan={5}
                    className="h-24 text-center text-muted-foreground"
                  >
                    {filtered ? (
                      <>
                        No jobs match these filters.{' '}
                        <Button
                          variant="link"
                          size="xs"
                          className="px-0"
                          onClick={clearFilters}
                        >
                          Clear filters
                        </Button>
                      </>
                    ) : (
                      'No jobs have run on this machine yet.'
                    )}
                  </TableCell>
                </TableRow>
              ) : null}
            </TableBody>
          </Table>
          {pages.isError ? (
            <ErrorState
              title="Couldn’t load the jobs"
              description={errorText(pages.error)}
              onRetry={() => void pages.refetch()}
              retrying={pages.isFetching}
            />
          ) : null}
          <MorePages
            hasMore={!!pages.hasNextPage}
            loading={pages.isFetchingNextPage}
            onMore={() => void pages.fetchNextPage()}
          />
        </>
      )}
    </ListPage>
  );
}

function JobRow({ job, now }: { job: Job; now: number }) {
  const navigate = useNavigate();
  const to = `/jobs/${job.id}`;
  const started = listedStart(job);
  return (
    <TableRow
      className="cursor-pointer"
      // A click anywhere on the row opens the job, as in the prototype; the
      // link in the first cell is the keyboard's way in.
      onClick={(event) => {
        const target = event.target as HTMLElement;
        if (target.closest('a, button, [role="menuitem"], [role="menu"]')) {
          return;
        }
        if (window.getSelection()?.toString()) return;
        navigate(to);
      }}
    >
      <TableCell className="h-10 whitespace-nowrap py-2">
        <Link
          to={to}
          className="underline-offset-4 hover:underline focus-visible:underline"
        >
          <JobTitle job={job} />
        </Link>
      </TableCell>
      <TableCell className="h-10 py-2">
        {job.project_name ? (
          <Link
            to={`/projects/${job.project_id}`}
            className="underline underline-offset-4"
          >
            {job.project_name}
          </Link>
        ) : (
          <span className="text-muted-foreground-strong">
            {jobProjectName(job)}
          </span>
        )}
      </TableCell>
      <TableCell className="h-10 py-2">
        {job.status ? <JobStatusBadge status={job.status} /> : null}
      </TableCell>
      <TableCell className="h-10 py-2">
        {started ? relativeTime(started, now) : EMPTY}
      </TableCell>
      <TableCell className="h-10 py-2 tabular-nums">
        {jobDuration(job, now) ?? EMPTY}
      </TableCell>
    </TableRow>
  );
}

/**
 * The end of the list: while the API has more pages, the next one loads
 * as this comes into view, and "Load more" does the same by keyboard.
 */
function MorePages({
  hasMore,
  loading,
  onMore,
}: {
  hasMore: boolean;
  loading: boolean;
  onMore: () => void;
}) {
  const marker = useRef<HTMLDivElement>(null);
  const onMoreRef = useRef(onMore);
  onMoreRef.current = onMore;
  useEffect(() => {
    const element = marker.current;
    if (!hasMore || loading || !element) return;
    if (typeof IntersectionObserver === 'undefined') return;
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) onMoreRef.current();
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, [hasMore, loading]);
  if (!hasMore) return null;
  return (
    <div ref={marker} className="flex items-center justify-end">
      <Button variant="outline" size="sm" loading={loading} onClick={onMore}>
        Load more
      </Button>
    </div>
  );
}
