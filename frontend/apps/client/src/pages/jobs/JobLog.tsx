// A job's log on its page: search, Copy and Download over the text the
// page holds (assumption 28 of https://github.com/nebari-dev/nebi/issues/740),
// then the log itself. The text comes from the shell's log reader
// (useJobLog): streamed in the browser, polled in the desktop window.

import { Button } from '@nebi/ui/components/ui/button';
import { Input } from '@nebi/ui/components/ui/input';
import { toast } from '@nebi/ui/components/ui/toast';
import { formatBytes } from '@nebi/ui/lib/format-bytes';
import { Search } from 'lucide-react';
import { Fragment, type ReactNode, useState } from 'react';
import { ApiError } from '@/api/errors';
import type { Job } from '@/api/types';
import {
  isDesktopWindow,
  useCapabilities,
  useSaveFile,
} from '@/hooks/useSystem';
import { errorText } from '@/lib/errors';
import { jobLogUrl } from './hooks';

interface JobLogProps {
  job: Job;
  text: string;
  /** Bytes the log dropped at its start: it keeps its last 1 MiB. */
  skippedBytes: number;
  running: boolean;
}

export function JobLog({ job, text, skippedBytes, running }: JobLogProps) {
  const [search, setSearch] = useState('');
  const query = search.trim().toLowerCase();
  const lines = text === '' ? [] : text.replace(/\n$/, '').split('\n');
  const matches = query
    ? lines.filter((line) => line.toLowerCase().includes(query)).length
    : 0;
  const empty = lines.length === 0;

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
      toast.add({ title: 'Log copied', type: 'success' });
    } catch {
      toast.add({
        title: 'Couldn’t copy the log',
        description: 'Select the text in the log and copy it instead.',
        type: 'error',
      });
    }
  };

  return (
    <>
      <div className="flex items-center gap-3">
        <div className="relative w-80">
          <Search
            className="pointer-events-none absolute top-1/2 left-3 z-10 size-[18px] -translate-y-1/2 text-muted-foreground"
            aria-hidden="true"
          />
          <Input
            type="search"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            placeholder="Search logs"
            aria-label="Search logs"
            className="pl-9"
          />
        </div>
        {query ? (
          <span className="text-muted-foreground text-sm" role="status">
            {matches === 0
              ? 'No matching lines'
              : matches === 1
                ? '1 matching line'
                : `${matches} matching lines`}
          </span>
        ) : null}
        <span className="flex-1" />
        <Button variant="outline" disabled={empty} onClick={() => void copy()}>
          Copy
        </Button>
        <DownloadLog jobId={job.id ?? ''} disabled={empty} />
      </div>
      {/* text-xs! because the shared stylesheet sizes .font-mono at 14px
          and pre at 15px outside a layer, which beats a utility; the
          prototype's log is 12px/16px. */}
      <div className="flex flex-col gap-3 rounded-md border border-border bg-card px-4 py-3 font-mono text-card-foreground text-xs! leading-4">
        {skippedBytes > 0 ? (
          <p className="text-muted-foreground">
            The first {formatBytes(skippedBytes)} of this log aren’t kept: Nebi
            keeps the last 1 MiB of a job’s output.
          </p>
        ) : null}
        {!empty ? (
          <pre
            role="log"
            aria-label="Job log"
            className="whitespace-pre-wrap break-words font-mono text-xs!"
          >
            {lines.map((line, index) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: a log line is its position; lines are only ever added at the end.
              <Fragment key={index}>
                <Highlighted line={line} query={query} />
                {'\n'}
              </Fragment>
            ))}
          </pre>
        ) : job.status === 'pending' ? (
          <p className="text-muted-foreground">
            Waiting to start. The log appears once the job runs.
          </p>
        ) : !running ? (
          <p className="text-muted-foreground">
            This job wrote nothing to its log.
          </p>
        ) : null}
        {running && job.status === 'running' ? (
          <p className="flex items-center gap-2 text-muted-foreground">
            <span
              className="size-1.5 rounded-full bg-success-foreground motion-safe:animate-pulse"
              aria-hidden="true"
            />
            Streaming: job in progress
          </p>
        ) : null}
      </div>
    </>
  );
}

/** The line with each match of query marked. */
function Highlighted({ line, query }: { line: string; query: string }) {
  if (!query) return <>{line}</>;
  const lower = line.toLowerCase();
  const parts: ReactNode[] = [];
  let from = 0;
  for (
    let at = lower.indexOf(query);
    at !== -1;
    at = lower.indexOf(query, from)
  ) {
    parts.push(line.slice(from, at));
    parts.push(
      <mark key={at} className="rounded-sm bg-warning text-warning-foreground">
        {line.slice(at, at + query.length)}
      </mark>,
    );
    from = at + query.length;
  }
  parts.push(line.slice(from));
  return <>{parts}</>;
}

/**
 * Why a save failed. invalid_path of POST /desktop/save-file is about the
 * file the user chose, not a project's folder, as the error map has it.
 */
function saveErrorText(error: unknown): string {
  if (error instanceof ApiError && error.code === 'invalid_path') {
    return 'The log can’t be written there. Choose another place.';
  }
  return errorText(error);
}

/**
 * Download: a link with a download attribute in the browser; in the
 * desktop window, the native save dialog (POST /desktop/save-file, kind
 * job_log), which writes the file itself (assumption 42).
 */
function DownloadLog({
  jobId,
  disabled,
}: {
  jobId: string;
  disabled: boolean;
}) {
  const capabilities = useCapabilities();
  const save = useSaveFile();
  if (capabilities.data && isDesktopWindow(capabilities.data)) {
    return (
      <Button
        variant="outline"
        disabled={disabled || save.isPending}
        loading={save.isPending}
        onClick={() =>
          save.mutate(
            { kind: 'job_log', job_id: jobId },
            {
              onSuccess: (saved) => {
                if (!saved) return; // The user cancelled the dialog.
                toast.add({
                  title: 'Log saved',
                  description: saved.path,
                  type: 'success',
                });
              },
              onError: (error) =>
                toast.add({
                  title: 'Couldn’t save the log',
                  description: saveErrorText(error),
                  type: 'error',
                }),
            },
          )
        }
      >
        Download
      </Button>
    );
  }
  if (disabled || !capabilities.data) {
    return (
      <Button variant="outline" disabled>
        Download
      </Button>
    );
  }
  return (
    <Button variant="outline" render={<a href={jobLogUrl(jobId)} download />}>
      Download
    </Button>
  );
}
