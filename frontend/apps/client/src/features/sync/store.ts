import { create } from 'zustand';
import type { Schemas } from '@/api/types';

// What the window remembers about a project's sync while it is open: the
// sync dialog that is open, the push job a button started (for its
// "Pushing…"), and the step that follows a job (a push after a rebase, a
// reset after an uninstall, a dialog after a refused push). Not server
// data; a reload clears it, as it clears the jobs this window watches.
// Kept outside the page so a follow-up survives leaving the project and
// coming back: SyncController runs it when it sees the job ended.

export type MissingVersion = Schemas['api.MissingVersion'];
export type TagSync = Schemas['api.TagSync'];

/** The sync dialog a project has open, and what it shows. */
export type SyncDialog =
  | {
      kind: 'first-push';
      /** The version to push; empty for the newest. */
      versionId: string;
      /** The name to fill in: the project's, or the one the server refused. */
      name?: string;
      /** Names the server answered server_name_taken for. */
      taken?: string[];
    }
  | {
      /** "New versions on the server": the versions split. */
      kind: 'versions';
      /** Set when Push to server opened it: the version to push. */
      push?: { versionId: string };
      /** The server's versions this machine lacks, the first first. */
      missing: MissingVersion[];
    }
  | {
      /** "Tags differ from the server". */
      kind: 'tags';
      /** What opened it: Push to server, Pull, or the banner's Choose. */
      mode: 'push' | 'pull' | 'banner';
      /** For a push: the version to push. */
      versionId?: string;
      tags: TagSync[];
    }
  | { kind: 'link' };

/** A job this window started for a project's sync, and what comes after it. */
export type SyncStep =
  | {
      kind: 'push';
      jobId: string;
      /** The version the push was for, for its button's "Pushing…". */
      versionId: string;
      /** The name a first push sent, to ask again when it is taken. */
      serverName?: string;
    }
  | {
      kind: 'rebase';
      jobId: string;
      /** Push this version, by its ID before the rebase, once it is done. */
      thenPush?: string;
      /** How many versions are moved, for the toasts. */
      count: number;
      /** How many of them the push leaves here (newer than thenPush). */
      left: number;
    }
  | {
      kind: 'reset';
      jobId: string;
      /** The unpushed versions it deletes. */
      unpushed: string[];
    }
  | {
      kind: 'uninstall-then-reset';
      jobId: string;
      /** The unpushed versions the user agreed to delete. */
      unpushed: string[];
      /** The toast the uninstall shows, which the reset carries on in. */
      toastId: string;
    };

interface SyncState {
  dialogs: Record<string, SyncDialog | undefined>;
  steps: Record<string, SyncStep | undefined>;
  openDialog: (projectId: string, dialog: SyncDialog) => void;
  closeDialog: (projectId: string) => void;
  setStep: (projectId: string, step: SyncStep | null) => void;
}

const without = <T>(record: Record<string, T>, key: string) => {
  const { [key]: _, ...rest } = record;
  return rest;
};

export const useSyncState = create<SyncState>((set) => ({
  dialogs: {},
  steps: {},
  openDialog: (projectId, dialog) =>
    set((s) => ({ dialogs: { ...s.dialogs, [projectId]: dialog } })),
  closeDialog: (projectId) =>
    set((s) => ({ dialogs: without(s.dialogs, projectId) })),
  setStep: (projectId, step) =>
    set((s) => ({
      steps: step
        ? { ...s.steps, [projectId]: step }
        : without(s.steps, projectId),
    })),
}));

/** Clears what the store remembers, for the tests. */
export function resetSyncState() {
  useSyncState.setState({ dialogs: {}, steps: {} });
}
