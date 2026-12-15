// Creating a project (/projects/new). A placeholder of the shell; part 3
// of https://github.com/nebari-dev/nebi/issues/740 builds the form.
import { DetailPage, PageHeading } from '@/components/layout/PageHeading';

export function Component() {
  return (
    <DetailPage>
      <PageHeading title="New project" />
    </DetailPage>
  );
}
