import { create } from 'zustand';
import type { VersionBrief } from '@/api/types';

// The version a row had installed when an install started from it, with
// the install's job: GET /projects clears installed_version while the
// project installs, and the row keeps showing the version it had until
// the install ends, as the prototype's (screens/x03). Not server data; a
// reload clears it. It is a deliberate exception to "no store copies a
// response": the version it keeps is one GET /projects no longer returns
// while the install runs, so no query holds it.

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
