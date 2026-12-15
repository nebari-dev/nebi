import { VersionName } from '@nebi/ui/components/version-name';
import type { Job } from '@/api/types';
import { jobTypeLabel } from '@/lib/jobs';
import { useJobVersion } from './hooks';

/**
 * What a job is called on the Jobs pages: its type, and the version it
 * recorded when it has one, as Create version “Added seaborn” (4a2e9f1).
 * The client API names a version only for the jobs that record one
 * (create, create version, import); for the others the type is the name.
 */
export function JobTitle({ job }: { job: Job }) {
  const version = useJobVersion(job);
  const recorded = version.data;
  return (
    <>
      {jobTypeLabel(job.type)}
      {recorded?.id ? (
        <>
          {' '}
          <VersionName
            version={{ id: recorded.id, description: recorded.description }}
          />
        </>
      ) : null}
    </>
  );
}
