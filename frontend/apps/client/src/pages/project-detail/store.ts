import { create } from 'zustand';

// What the project page remembers while the window is open, per project:
// whether the versions rail is hidden, the text of its search, and the
// last install started from this page, with its job, the version being
// deleted, and a push asked for from elsewhere (the "Push to server" of the
// toast of a created version), which the page runs, and the packages tab and
// platform, so choosing another version shows the same view of it. Not
// server data; a reload clears it.
//
// An install's job names its version (Job.version_id), but the page knows
// it from the moment it asked, before the job is read, and keeps it so its
// strips need no job query to place it. A new project's first install, from
// the create page, is a create job that names its version only once it has
// recorded it: its versionId is empty and the page takes the newest. A
// running or failed install the page did not start is placed by its job's
// version_id (useActiveInstall, useFailedInstall).

export interface PageInstall {
  /** The version installing; empty for a new project's first, not known yet. */
  versionId: string;
  jobId?: string;
  /** The success strip of a completed install was dismissed. */
  dismissed?: boolean;
}

/** Which packages the page shows. */
export interface PackagesView {
  tab: 'specified' | 'resolved';
  /** The platform chosen; none chosen shows this machine's. */
  platform?: string;
}

export const DEFAULT_PACKAGES_VIEW: PackagesView = { tab: 'specified' };

interface ProjectPageState {
  railHidden: boolean;
  versionSearch: Record<string, string>;
  packagesView: Record<string, PackagesView>;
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
  setPackagesView: (projectId: string, view: Partial<PackagesView>) => void;
  setInstall: (projectId: string, install: PageInstall | null) => void;
  setDeletingVersion: (versionId: string | null) => void;
  setPushRequest: (
    request: { projectId: string; versionId: string } | null,
  ) => void;
}

export const useProjectPageState = create<ProjectPageState>((set) => ({
  railHidden: false,
  versionSearch: {},
  packagesView: {},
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
  setPackagesView: (projectId, view) =>
    set((s) => ({
      packagesView: {
        ...s.packagesView,
        [projectId]: {
          ...DEFAULT_PACKAGES_VIEW,
          ...s.packagesView[projectId],
          ...view,
        },
      },
    })),
  setInstall: (projectId, install) =>
    set((s) => {
      const { [projectId]: _, ...rest } = s.installs;
      return { installs: install ? { ...rest, [projectId]: install } : rest };
    }),
}));
