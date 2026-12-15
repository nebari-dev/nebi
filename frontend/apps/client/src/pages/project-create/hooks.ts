// The create page's own hooks, built on the shared API module and hooks.

import { useEffect, useRef, useState } from 'react';
import { type CreateProjectRequest, projectsApi } from '@/api/projects';
import { useStartJob } from '@/hooks/useStartJob';

/** value, once it has not changed for ms. */
export function useDebounced<T>(value: T, ms = 250): T {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setSettled(value), ms);
    return () => clearTimeout(timer);
  }, [value, ms]);
  return settled;
}

/**
 * POST /projects, watching the create job, with the toast words of the
 * prototype. The job also installs the first version when install is set:
 * then, as the prototype's (screens/x10), the toast says the project is
 * created once the job reaches its install, and goes; the project page
 * shows the install in its strip.
 */
export function useCreateProjectJob() {
  const installing = useRef(false);
  const create = useStartJob(
    (body: CreateProjectRequest) => {
      installing.current = !!body.install;
      return projectsApi.create(body);
    },
    {
      handOff: (job) =>
        installing.current && job.stage === 'install'
          ? {
              title: `${job.project_name ?? 'The project'} created`,
              description: 'Its first version is saved. Installing it now.',
            }
          : null,
      completed: (job) => ({
        title: `${job.project_name ?? 'The project'} created`,
        description: installing.current
          ? 'Its first version is saved and installed.'
          : 'Its first version is saved on this machine. Install it when you need it.',
      }),
    },
  );
  return create;
}
