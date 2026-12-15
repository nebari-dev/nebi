// Any path of the app that is no page, the removed ones included
// (/login, /auth/callback, /settings, /admin/*, /remote/projects/:id,
// /registries/:registryId).

import { Button } from '@nebi/ui/components/ui/button';
import { Link } from 'react-router-dom';
import { ListPage, PageHeading } from '@/components/layout/PageHeading';

export function Component() {
  return (
    <ListPage>
      <PageHeading
        title="Page not found"
        description="There is no page at this address."
      />
      <div>
        <Button variant="secondary" render={<Link to="/projects" />}>
          Go to projects
        </Button>
      </div>
    </ListPage>
  );
}
