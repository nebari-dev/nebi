import { create } from 'zustand';

// What the user set on a list: its search, its sort and its filters, kept
// while the window is open so a list looks the same after visiting a
// project. One slice per list. Nothing here is server data.

export type SortDirection = 'asc' | 'desc';

export interface ProjectsListState {
  search: string;
  sort: { column: string; direction: SortDirection } | null;
}

export interface JobsListState {
  search: string;
  status: string[];
  type: string[];
  projectId: string | null;
  sort: 'newest' | 'oldest';
}

export interface ServerProjectsListState {
  search: string;
  sort: { column: 'name' | 'latest'; direction: SortDirection };
}

interface ListState {
  projects: ProjectsListState;
  jobs: JobsListState;
  serverProjects: ServerProjectsListState;
  setProjects: (patch: Partial<ProjectsListState>) => void;
  setJobs: (patch: Partial<JobsListState>) => void;
  setServerProjects: (patch: Partial<ServerProjectsListState>) => void;
  reset: () => void;
}

const initial = {
  projects: { search: '', sort: null },
  jobs: { search: '', status: [], type: [], projectId: null, sort: 'newest' },
  serverProjects: { search: '', sort: { column: 'name', direction: 'asc' } },
} satisfies Pick<ListState, 'projects' | 'jobs' | 'serverProjects'>;

export const useListState = create<ListState>((set) => ({
  ...initial,
  setProjects: (patch) =>
    set((state) => ({ projects: { ...state.projects, ...patch } })),
  setJobs: (patch) => set((state) => ({ jobs: { ...state.jobs, ...patch } })),
  setServerProjects: (patch) =>
    set((state) => ({ serverProjects: { ...state.serverProjects, ...patch } })),
  reset: () => set(initial),
}));
