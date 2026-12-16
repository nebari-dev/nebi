/** A role on a server project, as the API names it. */
export type Role = 'owner' | 'edit' | 'view';

/** The word for each role. Each role goes to a user or a group. */
export const ROLE_LABELS: Record<Role, string> = {
  owner: 'Owner',
  edit: 'Can edit',
  view: 'Can view',
};

/** What each role lets its holder do, as the share dialog's role menu says. */
export const ROLE_DESCRIPTIONS: Record<Role, string> = {
  owner: 'Push, manage access, delete the project',
  edit: 'Push. Can’t delete the project',
  view: 'Import and install. Can’t push',
};
