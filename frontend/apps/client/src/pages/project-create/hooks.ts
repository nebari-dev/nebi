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
 * prototype. The job also installs the first version when install is set,
 * so its end says which of the two happened.
 */
export function useCreateProjectJob() {
  const installing = useRef(false);
  const create = useStartJob(
    (body: CreateProjectRequest) => {
      installing.current = !!body.install;
      return projectsApi.create(body);
    },
    {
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
