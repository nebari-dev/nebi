import { create } from 'zustand';
import type { Job } from '@/api/types';

/**
 * The jobs this window watches: each shows as a toast until it ends
 * (assumption 25 of https://github.com/nebari-dev/nebi/issues/740). Kept
 * in memory only, so after a reload the window watches nothing and running
 * jobs are found on the Jobs page.
 */
export interface WatchedJob {
  /** The job as the call that started it answered. */
  job: Job;
  /** Words a screen gives for the toast; the defaults are in src/lib/jobs.ts. */
  messages?: JobMessages;
}

/** What the toast of a watched job says, when a screen knows better. */
export interface JobMessages {
  /** The title while it runs: "Installing ml-baseline…". */
  running?: string;
  /** The title and text when it completed. */
  completed?: (job: Job) => { title: string; description?: string };
  /** The title when it failed; the text is the error map's. */
  failed?: string;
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
