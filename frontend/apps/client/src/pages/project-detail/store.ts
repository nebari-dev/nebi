import { create } from 'zustand';

// What the project page remembers while the window is open, per project:
// whether the versions rail is hidden, the text of its search, and the
// last install started from this page, with its job (the API does not say
// which version an install job installs), the version being deleted, and
// a push asked for from elsewhere (the "Push to server" of the toast of a
// created version), which the page runs. Not server data; a reload clears
// it.

export interface PageInstall {
  /** The version installing; empty for a new project's first, not known yet. */
  versionId: string;
  jobId?: string;
  /** The success strip of a completed install was dismissed. */
  dismissed?: boolean;
}

interface ProjectPageState {
  railHidden: boolean;
  versionSearch: Record<string, string>;
  installs: Record<string, PageInstall>;
  /**
   * The version whose DELETE is about to go or in flight. Its details stop
   * reading its spec and packages, which would answer 404 once it is gone.
   */
  deletingVersion: string | null;
  /** A push of a version that the project page is to start. */
  pushRequest: { projectId: string; versionId: string } | null;
  setRailHidden: (hidden: boolean) => void;
  setVersionSearch: (projectId: string, search: string) => void;
  setInstall: (projectId: string, install: PageInstall | null) => void;
  setDeletingVersion: (versionId: string | null) => void;
  setPushRequest: (
    request: { projectId: string; versionId: string } | null,
  ) => void;
}

export const useProjectPageState = create<ProjectPageState>((set) => ({
  railHidden: false,
  versionSearch: {},
  installs: {},
  deletingVersion: null,
  pushRequest: null,
  setRailHidden: (railHidden) => set({ railHidden }),
  setPushRequest: (pushRequest) => set({ pushRequest }),
  setDeletingVersion: (deletingVersion) => set({ deletingVersion }),
  setVersionSearch: (projectId, search) =>
    set((s) => ({
      versionSearch: { ...s.versionSearch, [projectId]: search },
    })),
  setInstall: (projectId, install) =>
    set((s) => {
      const { [projectId]: _, ...rest } = s.installs;
      return { installs: install ? { ...rest, [projectId]: install } : rest };
    }),
}));
