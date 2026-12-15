// A project's page (/projects/:id). A placeholder of the shell: the
// project's name once loaded, in the shared loading and failed states.
// The screen agents build the page here; the sync pieces go in ./sync.

import { useParams } from 'react-router-dom';
import { DetailPage, PageHeading } from '@/components/layout/PageHeading';
import { QueryState } from '@/components/QueryState';
import { useProject } from '@/hooks/useProjects';

export function Component() {
  const { id = '' } = useParams();
  const project = useProject(id);
  return (
    <DetailPage>
      <QueryState query={project} what="the project">
        {(data) => <PageHeading title={data.name ?? 'Project'} />}
      </QueryState>
    </DetailPage>
  );
}
