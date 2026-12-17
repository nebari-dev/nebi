// A job's page (/jobs/:id): what the job is, its project, when it ran,
// why it failed (the error map's sentence and its error_details in words,
// assumption 21 of https://github.com/nebari-dev/nebi/issues/740), Cancel
// while it runs, View project once it ended, and its log, live while it
// runs (useJobLog: streamed in the browser, polled in the desktop window,
// assumption 39).

import { Banner } from '@nebi/ui/components/banner';
import { DetailSkeleton } from '@nebi/ui/components/loading-skeletons';
import { JobStatusBadge } from '@nebi/ui/components/state-badges';
import { ErrorState } from '@nebi/ui/components/state-blocks';
import { Button } from '@nebi/ui/components/ui/button';
import { toast } from '@nebi/ui/components/ui/toast';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@nebi/ui/components/ui/tooltip';
import { CircleAlert } from 'lucide-react';
import { type ReactNode, useEffect, useRef } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { ApiError } from '@/api/errors';
import type { Job } from '@/api/types';
import { ListPage } from '@/components/layout/PageHeading';
import { useJobLog } from '@/hooks/useJobLog';
import { useCancelJob, useJob } from '@/hooks/useJobs';
import { codeText, errorText, jobErrorText } from '@/lib/errors';
import { jobTypeLabel } from '@/lib/jobs';
import { isActiveStatus } from '@/lib/polling';
import { useWatchedJobs } from '@/store/watchedJobs';
import { Breadcrumb } from './Breadcrumb';
import { failureDetails } from './failure';
import { dateTime, EMPTY, jobDuration, jobProjectName } from './format';
import { isGone, useNow, useProjectIds } from './hooks';
import { JobLog } from './JobLog';
import { JobTitle } from './JobTitle';

export function Component() {
  const { id = '' } = useParams();
  const job = useJob(id);
  if (job.data) return <JobPage id={id} initial={job.data} />;
  if (job.error instanceof ApiError && job.error.code === 'unknown_job') {
    return <JobNotFound />;
  }
  return (
    <ListPage>
      {job.isError ? (
        <ErrorState
          title="Couldn’t load the job"
          description={errorText(job.error)}
          onRetry={() => void job.refetch()}
          retrying={job.isFetching}
        />
      ) : (
        <DetailSkeleton label="Loading the job" />
      )}
    </ListPage>
  );
}

/** A job the process no longer has: from before a restart, or dropped. */
function JobNotFound() {
  return (
    <main className="flex flex-col items-start gap-3 px-12 py-12">
      <h1 className="font-bold text-3xl text-foreground">Job not found</h1>
      <p className="text-muted-foreground text-sm">
        It may have been cleared from this machine.
      </p>
      <Button variant="outline" render={<Link to="/jobs" />}>
        Back to Jobs
      </Button>
    </main>
  );
}

function JobPage({ id, initial }: { id: string; initial: Job }) {
  const log = useJobLog(id);
  const job = log.job ?? initial;
  const active = isActiveStatus(job.status);
  const now = useNow(job.status === 'running');
  const navigate = useNavigate();
  const cancel = useCancelJob();
  const cancelling = useRef(false);
  const watched = useWatchedJobs((s) => !!s.jobs[id]);
  const projectIds = useProjectIds();
  const projectGone = !job.project_name || isGone(projectIds, job.project_id);

  // Cancelled from this page: say so, as the toast of a watched job does
  // (a watched job's own toast says it, so it is not said twice).
  useEffect(() => {
    if (!cancelling.current || active) return;
    cancelling.current = false;
    if (job.status !== 'cancelled' || watched) return;
    toast.add({
      title: 'Job cancelled',
      description: `${jobTypeLabel(job.type)}${job.project_name ? ` on ${job.project_name}` : ''}. Nothing changed.`,
    });
  }, [active, job.status, job.type, job.project_name, watched]);

  return (
    <ListPage>
      <div className="flex flex-col gap-3">
        <Breadcrumb parent="Jobs" to="/jobs">
          <JobTitle job={job} />
        </Breadcrumb>
        <div className="flex items-center gap-3">
          <div className="flex min-w-0 flex-1 items-center gap-3">
            <h1 className="font-bold text-3xl text-foreground">
              <JobTitle job={job} />
            </h1>
            {job.status ? <JobStatusBadge status={job.status} /> : null}
          </div>
          {active ? (
            <CancelJob
              job={job}
              pending={cancel.isPending}
              onCancel={() => {
                cancelling.current = true;
                cancel.mutate(id);
              }}
            />
          ) : (
            <Button
              variant="outline"
              disabled={projectGone}
              onClick={() => navigate(`/projects/${job.project_id}`)}
            >
              View project
            </Button>
          )}
        </div>
      </div>
      <dl className="flex flex-wrap gap-x-10 gap-y-3 text-sm leading-5">
        <Fact label="Project">
          {projectGone ? (
            jobProjectName(job, projectGone)
          ) : (
            <Link
              to={`/projects/${job.project_id}`}
              className="underline underline-offset-4"
            >
              {job.project_name}
            </Link>
          )}
        </Fact>
        <Fact label="Started">
          {job.started_at ? dateTime(job.started_at) : EMPTY}
        </Fact>
        <Fact label="Ended">
          {job.finished_at ? dateTime(job.finished_at) : EMPTY}
        </Fact>
        <Fact label="Duration">
          <span className="tabular-nums">{jobDuration(job, now) ?? EMPTY}</span>
        </Fact>
      </dl>
      {cancel.isError ? (
        <Banner
          variant="destructive"
          icon={<CircleAlert aria-hidden="true" />}
          title="Couldn’t cancel the job"
          description={errorText(cancel.error)}
        />
      ) : null}
      {job.status === 'failed' ? <JobFailed job={job} /> : null}
      <JobLog
        job={job}
        text={log.text}
        skippedBytes={log.skippedBytes}
        running={active && !log.done}
      />
      {log.error && !log.text ? (
        <ErrorState
          title="Couldn’t load the log"
          description={errorText(log.error)}
        />
      ) : null}
    </ListPage>
  );
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5">
      <dt className="font-medium text-muted-foreground">{label}</dt>
      <dd className="text-foreground">{children}</dd>
    </div>
  );
}

/**
 * Cancel job, for a pending or running job. A file removal cannot stop
 * part way, so its button is disabled and says why.
 */
function CancelJob({
  job,
  pending,
  onCancel,
}: {
  job: Job;
  pending: boolean;
  onCancel: () => void;
}) {
  if (job.type === 'delete_files') {
    return (
      <Tooltip>
        <TooltipTrigger
          render={
            <span
              // biome-ignore lint/a11y/noNoninteractiveTabindex: the tooltip says why the button is disabled, and a keyboard user reaches it by focus.
              tabIndex={0}
              className="inline-flex rounded-md outline-none focus-visible:ring-2 focus-visible:ring-ring"
            />
          }
        >
          <Button variant="outline" disabled>
            Cancel job
          </Button>
        </TooltipTrigger>
        <TooltipContent className="max-w-80">
          {codeText('not_cancellable')}
        </TooltipContent>
      </Tooltip>
    );
  }
  return (
    <Button variant="outline" loading={pending} onClick={onCancel}>
      Cancel job
    </Button>
  );
}

/**
 * "Job failed": the error map's sentence for the job's error_code (or the
 * prototype's sentence that points to the log, where the job's own error
 * is), and the facts of its error_details under it.
 */
function JobFailed({ job }: { job: Job }) {
  const details = failureDetails(job);
  return (
    <Banner
      variant="destructive"
      icon={<CircleAlert aria-hidden="true" />}
      title="Job failed"
      description={
        <>
          {/* Plain text, as the prototype: a <p> here takes the alert's
              relaxed leading and grows the banner. */}
          {jobErrorText(job)}
          {details.length ? (
            <ul className="list-disc pl-4">
              {details.map((line) => (
                <li key={line}>{line}</li>
              ))}
            </ul>
          ) : null}
        </>
      }
    />
  );
}
