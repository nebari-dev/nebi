// The Projects page (/projects). A placeholder of the shell: the heading,
// and the empty state of the prototype when there is no project; part 2
// of https://github.com/nebari-dev/nebi/issues/740 builds the table.

import { EmptyState } from '@nebi/ui/components/state-blocks';
import { Button } from '@nebi/ui/components/ui/button';
import { Plus } from 'lucide-react';
import { Link } from 'react-router-dom';
import { ListPage, PageHeading } from '@/components/layout/PageHeading';
import { QueryState } from '@/components/QueryState';
import { useProjects } from '@/hooks/useProjects';
import { useServerStatus } from '@/hooks/useServer';

export function Component() {
  const projects = useProjects();
  return (
    <ListPage>
      <PageHeading
        title="Projects"
        description="Projects you’ve created or imported onto this machine"
      />
      <QueryState query={projects} what="the projects">
        {(data) =>
          data.projects?.length ? (
            <ul className="flex flex-col gap-2 text-sm">
              {data.projects.map((project) => (
                <li key={project.id}>
                  <Link
                    to={`/projects/${project.id}`}
                    className="font-medium underline-offset-4 hover:underline"
                  >
                    {project.name}
                  </Link>
                </li>
              ))}
            </ul>
          ) : (
            <NoProjects />
          )
        }
      </QueryState>
    </ListPage>
  );
}

function NoProjects() {
  const server = useServerStatus();
  const connected = !!server.data?.connection;
  return (
    <EmptyState
      title="No projects yet"
      description={
        connected
          ? 'Create one locally, or import one from your server or a registry.'
          : 'Create a project locally, or bring one in from your team’s server or a registry.'
      }
      actions={
        <>
          <Button render={<Link to="/projects/new" />}>
            <Plus aria-hidden="true" />
            New project
          </Button>
          {connected ? (
            <>
              <Button variant="secondary" render={<Link to="/server" />}>
                Import from server
              </Button>
              <Button variant="secondary" render={<Link to="/registries" />}>
                Import from registry
              </Button>
            </>
          ) : (
            <>
              <Button variant="secondary" render={<Link to="/server" />}>
                Connect to server
              </Button>
              <Button variant="secondary" render={<Link to="/registries" />}>
                Add a registry
              </Button>
            </>
          )}
        </>
      }
    />
  );
}
