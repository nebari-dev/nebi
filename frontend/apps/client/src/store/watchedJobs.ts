import { create } from 'zustand';
import type { Job } from '@/api/types';

/**
 * The jobs this window watches: each shows as a toast until it ends
 * (assumption 25 of https://github.com/nebari-dev/nebi/issues/740). Kept
 * in memory only, so after a reload the window watches nothing and running
 * jobs are found on the Jobs page.
 */
interface WatchedJob {
  /** The job as the call that started it answered. */
  job: Job;
  /** Words a screen gives for the toast; the defaults are in src/lib/jobs.ts. */
  messages?: JobMessages;
}

/** The action of an ended job's toast, in place of "Open project" or "View job". */
export interface JobToastAction {
  label: string;
  /** Run on a click, with a way to go to another page. */
  onClick: (at: { navigate: (to: string) => void }) => void;
}

/** What the toast of a watched job says, when a screen knows better. */
export interface JobMessages {
  /** The title while it runs: "Installing ml-baseline…". */
  running?: string;
  /** The text under the title while it runs. */
  description?: string;
  /**
   * The toast to show the job in. A job given the ID of a toast that is
   * still open carries on in it, so the steps of one action share a toast.
   */
  toastId?: string;
  /**
   * The title and text when it completed. With action, the toast's action
   * is that one ("Push to server"); with action null, it has none and
   * goes by itself. Null says nothing: the toast stays as it is for the
   * next step, started with the same toastId.
   */
  completed?: (job: Job) => {
    title: string;
    description?: string;
    action?: JobToastAction | null;
  } | null;
  /**
   * The title, text and action when it was cancelled, for a job a cancel
   * does not always undo (an import whose install was cancelled keeps the
   * project). Undefined, or no function, says the default: nothing changed.
   */
  cancelled?: (job: Job) =>
    | {
        title: string;
        description?: string;
        action?: JobToastAction | null;
      }
    | undefined;
  /**
   * The title when it failed; the text is the error map's. Null closes
   * the toast: the screen shows the failure where it belongs, at a field.
   */
  failed?: string | ((job: Job) => string | null);
  /**
   * Called once when the job completed, with where the window is and a
   * way to go elsewhere: to select what the job made, for instance.
   */
  onCompleted?: (
    job: Job,
    at: { pathname: string; navigate: (to: string) => void },
  ) => void;
  /**
   * Ends the toast early, while the job runs: once it returns words for
   * the job as it is, the toast says them as a success and goes, and the
   * end of the job raises a toast only if the job did not complete. For a
   * part of a job its page shows itself (the install of a new project:
   * the project page's install strip).
   */
  handOff?: (job: Job) => { title: string; description?: string } | null;
}

interface WatchedJobsState {
  jobs: Record<string, WatchedJob>;
  watch: (job: Job, messages?: JobMessages) => void;
  unwatch: (id: string) => void;
}

export const useWatchedJobs = create<WatchedJobsState>((set) => ({
  jobs: {},
  watch: (job, messages) => {
    const id = job.id;
    if (!id) return;
    set((state) => ({ jobs: { ...state.jobs, [id]: { job, messages } } }));
  },
  unwatch: (id) =>
    set((state) => {
      const { [id]: _, ...rest } = state.jobs;
      return { jobs: rest };
    }),
}));
