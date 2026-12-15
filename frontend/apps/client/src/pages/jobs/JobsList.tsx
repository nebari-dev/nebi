// The Jobs page (/jobs). A placeholder of the shell; part 5 of
// https://github.com/nebari-dev/nebi/issues/740 builds the list.
import { ListPage, PageHeading } from '@/components/layout/PageHeading';

export function Component() {
  return (
    <ListPage>
      <PageHeading
        title="Jobs"
        description="Background tasks running on this machine"
      />
    </ListPage>
  );
}
