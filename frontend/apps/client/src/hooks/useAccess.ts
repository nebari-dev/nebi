// The query keys of access to a project on the server, by a local project
// or by a server project. The hooks that read and change access are in
// src/features/access/hooks.ts; the pattern is described in useProjects.ts.

import type { AccessTarget } from '@/api/access';

export const accessKeys = {
  all: ['access'] as const,
  target: (target: AccessTarget) =>
    [
      ...accessKeys.all,
      target.local !== undefined ? 'local' : 'server',
      target.local ?? target.server,
    ] as const,
};
