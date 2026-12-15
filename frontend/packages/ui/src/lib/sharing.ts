// What the share dialog shows and says, shared by both apps so the words are
// the prototype's in each (https://github.com/nebari-dev/nebi/issues/742,
// assumptions 34 and 39). Pure functions: no component, no API.
import type { Role } from '@nebi/ui/lib/roles';

/** What a share is given to. */
export type SubjectKind = 'user' | 'group';

/** A user or a group, as a share names it. */
export interface ShareSubject {
  kind: SubjectKind;
  /** The user's or the group's ID: the only safe key for it. */
  id: string;
  /** The username or the group's name. Empty for one the server no longer has. */
  name: string;
}

/** One share of a project: a role given to a user or a group. */
export interface ShareEntry {
  subject: ShareSubject;
  role: Role;
}

/** The roles, highest first, as the role menu lists them. */
export const ROLES: readonly Role[] = ['owner', 'edit', 'view'];

/** The same subject: kind and ID, never the name. */
export function sameSubject(a: ShareSubject, b: ShareSubject): boolean {
  return a.kind === b.kind && a.id === b.id;
}

/** The name to show, also for a user or a group the server no longer has. */
export function subjectLabel(subject: ShareSubject): string {
  if (subject.name) return subject.name;
  return subject.kind === 'group' ? 'Unknown group' : 'Unknown user';
}

/** Two letters for the avatar: the initials of the name's first two words. */
export function subjectInitials(subject: ShareSubject): string {
  if (!subject.name) return '?';
  const words = subject.name.split(/[\s._@-]+/).filter(Boolean);
  const letters =
    words.length > 1
      ? `${words[0][0]}${words[1][0]}`
      : subject.name.slice(0, 2);
  return letters.toUpperCase();
}

/**
 * The shares whose role nobody can change or remove: the project's last
 * share with Owner, of a user or of a group. A project always keeps an
 * owner (assumption 4), so the dialog offers no menu for it.
 */
export function isLastOwner(entry: ShareEntry, shares: ShareEntry[]): boolean {
  return (
    entry.role === 'owner' &&
    shares.filter((share) => share.role === 'owner').length === 1
  );
}

const NOW_CAN: Record<Role, string> = {
  owner: 'is now an owner of',
  edit: 'can now edit',
  view: 'can now view',
};

/** A change the dialog made, for its toast. */
export type ShareChange =
  | { kind: 'given'; subject: ShareSubject; role: Role }
  | { kind: 'changed'; subject: ShareSubject; role: Role; previous: Role }
  | { kind: 'removed'; subject: ShareSubject; previous: Role };

/**
 * The toast after a change, in the prototype's words: "Shared <project>",
 * "Access updated" and "Access removed", each with Undo where the page
 * offers it.
 */
export function shareToastText(
  change: ShareChange,
  projectName: string,
): { title: string; description: string } {
  const who = subjectLabel(change.subject);
  switch (change.kind) {
    case 'given':
      return {
        title: `Shared ${projectName}`,
        description: `${who} ${NOW_CAN[change.role]} this project.`,
      };
    case 'changed':
      return {
        title: 'Access updated',
        description: `${who} ${NOW_CAN[change.role]} ${projectName}.`,
      };
    case 'removed':
      return {
        title: 'Access removed',
        description: `${who} can no longer open ${projectName}.`,
      };
  }
}

/**
 * What Undo writes to put back what the dialog showed before the change
 * (assumption 39): no share after a give, the old role otherwise.
 */
export function undoOf(change: ShareChange): {
  subject: ShareSubject;
  role: Role | null;
} {
  switch (change.kind) {
    case 'given':
      return { subject: change.subject, role: null };
    case 'changed':
      return { subject: change.subject, role: change.previous };
    case 'removed':
      return { subject: change.subject, role: change.previous };
  }
}
