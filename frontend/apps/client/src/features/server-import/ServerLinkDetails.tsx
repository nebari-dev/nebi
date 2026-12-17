// The details of a project's server links (GET /projects/{id}/server-links,
// "Remote details" of https://github.com/nebari-dev/nebi/issues/649 under
// its name in https://github.com/nebari-dev/nebi/issues/734): for each
// link, the server, the server project, whether it is gone or no longer
// shared and since when, the user's role and the owners, when the server's
// line was last read, how many versions it holds, and the sync state.
// Everything is read from this machine, so it works with no connection.
// Each link can be unlinked.
//
// Takes the project's ID only, for the project page to place where the
// link details belong (part 8 of https://github.com/nebari-dev/nebi/issues/740).
import { Button } from '@nebi/ui/components/ui/button';
import { ROLE_LABELS, type Role } from '@nebi/ui/lib/roles';
import type { ReactNode } from 'react';
import type { Schemas } from '@/api/types';
import { QueryState } from '@/components/QueryState';
import { useDialogTarget } from '@/hooks/useDialogTarget';
import { useProject, useServerLinks } from '@/hooks/useProjects';
import { useServerStatus } from '@/hooks/useServer';
import { clockTime, hostOf, lastSynced, subjectName, syncText } from './format';
import { UnlinkFromServerDialog } from './UnlinkFromServerDialog';

type ServerLink = Schemas['api.ServerLink'];

/** What the last refresh found, and since when. */
function statusText(link: ServerLink): string {
  const since = link.status_at ? ` since ${clockTime(link.status_at)}` : '';
  if (link.status === 'gone') return `Deleted on the server${since}`;
  if (link.status === 'denied') return `Access removed${since}`;
  if (!link.active) return 'Not syncing: its server isn’t the connected one';
  return link.sync ? syncText(link.sync) : 'Linked';
}

function LinkFact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <dt className="text-muted-foreground text-xs">{label}</dt>
      <dd className="text-foreground text-sm">{children}</dd>
    </div>
  );
}

export function ServerLinkDetails({ projectId }: { projectId: string }) {
  const links = useServerLinks(projectId);
  const project = useProject(projectId);
  const server = useServerStatus();
  const me = server.data?.connection?.user_id;
  const unlinking = useDialogTarget<ServerLink>();

  return (
    <QueryState query={links} what="the server links">
      {(data) => {
        const list = data.server_links ?? [];
        if (list.length === 0) {
          return (
            <p className="text-muted-foreground text-sm">
              This project isn’t on a server.
            </p>
          );
        }
        return (
          <div className="flex flex-col gap-3">
            {list.map((link) => {
              const host = hostOf(link.server_url);
              return (
                <section
                  key={link.id}
                  aria-label={`${link.server_project_name} on ${host}`}
                  className="flex flex-col gap-3 rounded-md border border-border bg-card p-4"
                >
                  <div className="flex items-center justify-between gap-4">
                    <h3 className="font-semibold text-foreground text-sm">
                      {link.server_project_name}
                    </h3>
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => unlinking.show(link)}
                    >
                      Unlink from server
                    </Button>
                  </div>
                  <dl className="grid grid-cols-2 gap-x-12 gap-y-3">
                    <LinkFact label="Server">{host}</LinkFact>
                    <LinkFact label="Status">{statusText(link)}</LinkFact>
                    <LinkFact label="Your role">
                      {link.role ? ROLE_LABELS[link.role as Role] : 'Not known'}
                    </LinkFact>
                    <LinkFact label="Owners">
                      {link.owners?.length
                        ? link.owners
                            .map((owner) => subjectName(owner, me))
                            .join(', ')
                        : 'Not known'}
                    </LinkFact>
                    <LinkFact label="Last synced">
                      {lastSynced(link.synced_at)}
                    </LinkFact>
                    <LinkFact label="Versions on the server">
                      {link.server_versions ?? 0}
                    </LinkFact>
                  </dl>
                </section>
              );
            })}
            {unlinking.target ? (
              <UnlinkFromServerDialog
                projectId={projectId}
                projectName={project.data?.name ?? ''}
                linkId={unlinking.target.id ?? ''}
                host={hostOf(unlinking.target.server_url)}
                open={unlinking.open}
                onOpenChange={unlinking.onOpenChange}
                onClosed={unlinking.clear}
              />
            ) : null}
          </div>
        );
      }}
    </QueryState>
  );
}
