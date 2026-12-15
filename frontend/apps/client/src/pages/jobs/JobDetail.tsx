// A job's page (/jobs/:id). A placeholder of the shell: the job's name
// once loaded, in the shared loading and failed states; part 5 of
// https://github.com/nebari-dev/nebi/issues/740 builds the page.

import { useParams } from 'react-router-dom';
import { DetailPage, PageHeading } from '@/components/layout/PageHeading';
import { QueryState } from '@/components/QueryState';
import { useJob } from '@/hooks/useJobs';
import { jobTypeLabel } from '@/lib/jobs';

export function Component() {
  const { id = '' } = useParams();
  const job = useJob(id);
  return (
    <DetailPage>
      <QueryState query={job} what="the job">
        {(data) => (
          <PageHeading
            title={jobTypeLabel(data.type)}
            description={data.project_name}
          />
        )}
      </QueryState>
    </DetailPage>
  );
}
