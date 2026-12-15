import { create } from 'zustand';
import type { VersionBrief } from '@/api/types';

// The version a row had installed when an install started from it, with
// the install's job: GET /projects clears installed_version while the
// project installs, and the row keeps showing the version it had until
// the install ends, as the prototype's (screens/x03). Not server data; a
// reload clears it.

export interface KeptInstall {
  version: VersionBrief;
  jobId: string;
}

interface ProjectsListPageState {
  kept: Record<string, KeptInstall>;
  keep: (projectId: string, kept: KeptInstall | null) => void;
}

export const useProjectsListPageState = create<ProjectsListPageState>(
  (set) => ({
    kept: {},
    keep: (projectId, kept) =>
      set((s) => {
        const { [projectId]: _, ...rest } = s.kept;
        return { kept: kept ? { ...rest, [projectId]: kept } : rest };
      }),
  }),
);
