// Test helpers of the Jobs pages: jobs to answer with, and a stand-in
// EventSource for the log stream the browser follows.
import { HttpResponse, http } from 'msw';
import type { Job } from '@/api/types';
import { api } from '@/test/render';

export const PROJECT = 'a1b2c3d4-0000-4000-8000-000000000001';
export const VERSION =
  '7f3d2b1a9c8e7d6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c4d3e2f';

export function aJob(patch: Partial<Job> = {}): Job {
  return {
    id: 'job-1',
    type: 'install',
    status: 'completed',
    project_id: PROJECT,
    project_name: 'alpha',
    created_at: '2026-12-15T11:33:58Z',
    started_at: '2026-12-15T11:34:00Z',
    finished_at: '2026-12-15T11:34:42Z',
    ...patch,
  };
}

/** GET /projects: the projects on this machine, PROJECT (alpha) among them. */
export const projectsHandler = http.get(api('/projects'), () =>
  HttpResponse.json({
    projects: [
      { id: PROJECT, name: 'alpha' },
      { id: 'p-2', name: 'beta' },
      { id: 'p-3', name: 'Project_1' },
    ],
  }),
);

/** GET /projects/{PROJECT}/versions/{VERSION}: the version jobs record. */
export const versionHandler = http.get(
  api(`/projects/${PROJECT}/versions/${VERSION}`),
  () =>
    HttpResponse.json({
      id: VERSION,
      description: 'Added scipy for the new solver',
    }),
);

type Listener = (event: MessageEvent<string>) => void;

/** A stand-in EventSource the test drives; the last one made is `last`. */
export class FakeEventSource {
  static last: FakeEventSource | undefined;
  static readonly CLOSED = 2;
  readyState = 1;
  url: string;
  onerror: (() => void) | null = null;
  listeners = new Map<string, Listener[]>();
  constructor(url: string) {
    this.url = url;
    FakeEventSource.last = this;
  }
  addEventListener(type: string, listener: Listener) {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), listener]);
  }
  emit(type: string, data: string) {
    for (const l of this.listeners.get(type) ?? []) {
      l(new MessageEvent(type, { data }));
    }
  }
  /** Sends text as the stream's log events do. */
  log(text: string) {
    this.emit('log', JSON.stringify(text));
  }
  close() {
    this.readyState = 2;
  }
}
