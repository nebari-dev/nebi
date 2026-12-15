// A job's log on its page: the log viewer of @nebi/ui (search over the
// text the page holds, assumption 28 of
// https://github.com/nebari-dev/nebi/issues/740), with Copy and Download.
// The text comes from the shell's log reader (useJobLog): streamed in the
// browser, polled in the desktop window.

import { LogViewer } from '@nebi/ui/components/log-viewer';
import { Button } from '@nebi/ui/components/ui/button';
import { toast } from '@nebi/ui/components/ui/toast';
import { ApiError } from '@/api/errors';
import type { Job } from '@/api/types';
import {
  isDesktopWindow,
  useCapabilities,
  useSaveFile,
} from '@/hooks/useSystem';
import { errorText } from '@/lib/errors';
import { logWithError } from './format';
import { jobLogUrl } from './hooks';

interface JobLogProps {
  job: Job;
  text: string;
  /** Bytes the log dropped at its start: it keeps its last 1 MiB. */
  skippedBytes: number;
  running: boolean;
}

export function JobLog({
  job,
  text: streamed,
  skippedBytes,
  running,
}: JobLogProps) {
  // A failed job's own message is read here, not in the banner.
  const text = logWithError(streamed, job);
  const empty = text === '';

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
    <LogViewer
      text={text}
      skippedBytes={skippedBytes}
      progress={
        job.status === 'pending'
          ? 'waiting'
          : running && job.status === 'running'
            ? 'streaming'
            : 'ended'
      }
      actions={
        <>
          <Button
            variant="outline"
            disabled={empty}
            onClick={() => void copy()}
          >
            Copy
          </Button>
          <DownloadLog jobId={job.id ?? ''} disabled={empty} />
        </>
      }
    />
  );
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
