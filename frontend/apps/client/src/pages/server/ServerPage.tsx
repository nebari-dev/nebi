// The Server page (/server), as the prototype has it. Not connected: the
// empty state and "Connect server". Connected: who and where (Connected
// to, Signed in as, Last synced with its refresh), Disconnect, the banner
// for an expired sign-in or a server that cannot be reached (the only
// place it shows: answer 7 of https://github.com/nebari-dev/nebi/issues/739),
// and the server's projects with their imports.
//
// Reads: GET /server (polled), GET /server/projects (this machine's copy,
// polled) and GET /projects (which copies are being imported). The copy is
// read from the server with POST /server/projects/refresh: by the refresh
// button, and once when it was never read.

import { Banner } from '@nebi/ui/components/banner';
import { TableSkeleton } from '@nebi/ui/components/loading-skeletons';

import { EmptyState, ErrorState } from '@nebi/ui/components/state-blocks';
import { Button } from '@nebi/ui/components/ui/button';
import { toast } from '@nebi/ui/components/ui/toast';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@nebi/ui/components/ui/tooltip';
import { useQueryClient } from '@tanstack/react-query';
import { RefreshCw, TriangleAlert, WifiOff } from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { isApiError } from '@/api/errors';
import type { ServerConnection } from '@/api/types';
import { ListPage, PageHeading } from '@/components/layout/PageHeading';
import { MorePages } from '@/components/MorePages';
import { QueryState } from '@/components/QueryState';
import { clockTime, hostOf, lastSynced } from '@/features/server-import/format';
import {
  type ImportKind,
  ImportServerProjectDialog,
  type ServerProject,
} from '@/features/server-import/ImportServerProjectDialog';
import {
  usePendingImportStates,
  usePendingImports,
} from '@/features/server-import/pending';
import { useDialogTarget } from '@/hooks/useDialogTarget';
import { projectKeys, useProjects } from '@/hooks/useProjects';
import {
  serverKeys,
  useServerStatus,
  useVerifyServer,
} from '@/hooks/useServer';
import { SERVER_UNAVAILABLE_TEXT } from '@/hooks/useServerActions';
import {
  cachedServerProjects,
  useRefreshServerProjects,
  useServerProjectPages,
} from '@/hooks/useServerProjects';
import { errorText } from '@/lib/errors';
import { useListState } from '@/store/listState';
import { ConnectDialog } from './ConnectDialog';
import { DisconnectDialog } from './DisconnectDialog';
import { serverProjectSort, withPendingImport } from './logic';
import { Fact } from './parts';
import { ServerProjectActions } from './ServerProjectActions';
import { ServerProjectsTable } from './ServerProjectsTable';

export function ServerPage() {
  const status = useServerStatus();
  return (
    <ListPage>
      <QueryState query={status} what="the server connection">
        {(data) =>
          data.connection ? (
            <Connected connection={data.connection} />
          ) : (
            <NotConnected />
          )
        }
      </QueryState>
    </ListPage>
  );
}

function NotConnected() {
  // /server?dialog=connect opens the dialog: the projects list's
  // "Connect to server" links here.
  const [params] = useSearchParams();
  const [open, setOpen] = useState(() => params.get('dialog') === 'connect');
  return (
    <>
      <PageHeading title="Server" description="Not connected" />
      <EmptyState
        title="No server connected"
        description="Connect your team’s Nebi server to browse and import shared projects."
        actions={<Button onClick={() => setOpen(true)}>Connect server</Button>}
      />
      <ConnectDialog open={open} onOpenChange={setOpen} />
    </>
  );
}

/** Re-renders every 30 seconds, so "Last synced" keeps up. */
function useNow(): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 30_000);
    return () => window.clearInterval(timer);
  }, []);
  return now;
}

/** The server's projects on their first load, here and on the server. */
const projectsLoading = (
  <TableSkeleton
    label="Loading the server’s projects"
    search
    columns={[
      { label: 'Project', className: 'w-[330px]' },
      { label: 'Latest version' },
      { label: 'Owners', className: 'w-[200px]' },
      { label: 'Your role', className: 'w-[130px]' },
      { label: 'Actions', className: 'w-[224px]' },
    ]}
  />
);

type OpenDialog = { kind: 'connect' } | { kind: 'disconnect' };

function Connected({ connection }: { connection: ServerConnection }) {
  const host = hostOf(connection.url);
  const expired = !!connection.auth_expired;
  const unreachableSince = connection.unreachable_since;
  const now = useNow();
  const queryClient = useQueryClient();
  const [dialog, setDialog] = useState<OpenDialog | null>(null);
  const importing = useDialogTarget<{
    project: ServerProject;
    how: ImportKind;
  }>();
  const closeDialog = (open: boolean) => {
    if (!open) setDialog(null);
  };

  const search = useListState((s) => s.serverProjects.search);
  const sort = useListState((s) => s.serverProjects.sort);
  // Off while a disconnect runs: the list is refused once it is done.
  const [disconnecting, setDisconnecting] = useState(false);
  const list = useServerProjectPages(
    { search, sort: serverProjectSort(sort) },
    !disconnecting,
  );
  const firstPage = list.data?.pages[0];
  const loaded = useMemo(() => cachedServerProjects(list.data), [list.data]);
  const projects = useProjects();
  const refresh = useRefreshServerProjects();
  const verify = useVerifyServer();

  const syncedAt = firstPage?.synced_at ?? connection.projects_synced_at;
  const neverSynced = list.isSuccess && !firstPage?.synced_at;

  const runRefresh = () =>
    refresh.mutate(undefined, {
      onSettled: () => {
        void queryClient.invalidateQueries({ queryKey: serverKeys.status() });
        void queryClient.invalidateQueries({ queryKey: projectKeys.all });
      },
      onError: (error) => {
        // A list that was never read shows its failure in place of the
        // list, and the banner says these two once the connection is read
        // again.
        if (
          neverSynced ||
          (isApiError(error) &&
            (error.code === 'server_unreachable' ||
              error.code === 'server_auth_expired'))
        ) {
          return;
        }
        toast.add({
          type: 'error',
          title: 'Couldn’t refresh the project list',
          description: errorText(error),
        });
      },
    });

  // A list that was never read is empty until a refresh: read it once.
  const refreshedOnce = useRef(false);
  // biome-ignore lint/correctness/useExhaustiveDependencies: once per visit.
  useEffect(() => {
    if (neverSynced && !expired && !refreshedOnce.current) {
      refreshedOnce.current = true;
      runRefresh();
    }
  }, [neverSynced, expired]);

  const localStates = useMemo(
    () =>
      new Map(
        (projects.data?.projects ?? []).map((p) => [p.id ?? '', p.state]),
      ),
    [projects.data],
  );
  // The imports started here, folded into their rows until the server's
  // list names their copy (see withPendingImport).
  const pendingImports = usePendingImportStates();
  const forgetImport = usePendingImports((s) => s.remove);
  const rowsOf = (projects: ServerProject[]) =>
    projects.map((p) =>
      withPendingImport(p, pendingImports.get(p.id ?? ''), localStates),
    );
  const settled = rowsOf(loaded)
    .filter((row) => row.settled)
    .map((row) => row.project.id ?? '')
    .join(' ');
  useEffect(() => {
    for (const id of settled.split(' ').filter(Boolean)) forgetImport(id);
  }, [settled, forgetImport]);

  const unavailable = expired
    ? 'Sign in again to import projects.'
    : unreachableSince
      ? SERVER_UNAVAILABLE_TEXT.unreachable
      : undefined;
  const syncing = refresh.isPending;

  return (
    <>
      <h1 className="font-bold text-3xl text-foreground">Server</h1>
      <div className="flex items-center justify-between gap-4">
        <dl className="flex gap-12">
          <Fact label="Connected to">{host}</Fact>
          <Fact label="Signed in as">{connection.signed_in_as}</Fact>
          <Fact label="Last synced">
            <span aria-live="polite">
              {syncing ? 'Syncing…' : lastSynced(syncedAt, now)}
            </span>
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    variant="secondary"
                    size="icon-xs"
                    onClick={runRefresh}
                    disabled={syncing || expired}
                    aria-label="Refresh the server’s project list"
                  />
                }
              >
                <RefreshCw
                  aria-hidden="true"
                  className={syncing ? 'motion-safe:animate-spin' : undefined}
                />
              </TooltipTrigger>
              <TooltipContent>Refresh</TooltipContent>
            </Tooltip>
          </Fact>
        </dl>
        <Button
          variant="destructive"
          onClick={() => setDialog({ kind: 'disconnect' })}
        >
          Disconnect
        </Button>
      </div>
      {expired ? (
        <Banner
          variant="warning"
          icon={<TriangleAlert aria-hidden="true" />}
          title="Sign-in expired"
          description={`Nothing syncs with ${host} until you sign in again. Projects on this machine keep working.`}
          action={
            <Button size="sm" onClick={() => setDialog({ kind: 'connect' })}>
              Sign in again
            </Button>
          }
        />
      ) : unreachableSince ? (
        <Banner
          variant="warning"
          icon={<WifiOff aria-hidden="true" />}
          title={`Can’t reach ${host}`}
          description={`It hasn’t answered since ${clockTime(unreachableSince, now)}. Nothing syncs until it does. Projects on this machine keep working.`}
          action={
            <Button
              size="sm"
              loading={verify.isPending}
              loadingText="Try again"
              onClick={() =>
                verify.mutate(undefined, {
                  onError: () =>
                    void queryClient.invalidateQueries({
                      queryKey: serverKeys.status(),
                    }),
                })
              }
            >
              Try again
            </Button>
          }
        />
      ) : null}
      {neverSynced && refresh.isError ? (
        <ErrorState
          title="Couldn’t load the server’s projects"
          description={errorText(refresh.error)}
          onRetry={expired ? undefined : runRefresh}
          retrying={syncing}
        />
      ) : neverSynced ? (
        projectsLoading
      ) : (
        <QueryState
          query={list}
          what="the server’s projects"
          loading={projectsLoading}
        >
          {() => {
            const rows = rowsOf(loaded);
            const importingIds = new Set(
              rows.filter((r) => r.importing).map((r) => r.project.id),
            );
            return (
              <ServerProjectsTable
                projects={rows.map((r) => r.project)}
                me={connection.user_id}
                actions={(project) => (
                  <ServerProjectActions
                    project={project}
                    localStates={localStates}
                    importing={importingIds.has(project.id)}
                    unavailable={unavailable}
                    onImport={(p, how) => importing.show({ project: p, how })}
                  />
                )}
              />
            );
          }}
        </QueryState>
      )}
      {list.isSuccess && !neverSynced ? (
        <MorePages
          hasMore={!!list.hasNextPage}
          loading={list.isFetchingNextPage}
          onMore={() => void list.fetchNextPage()}
        />
      ) : null}
      <ConnectDialog
        open={dialog?.kind === 'connect'}
        onOpenChange={closeDialog}
        reconnectUrl={connection.url}
      />
      <DisconnectDialog
        host={host}
        open={dialog?.kind === 'disconnect'}
        onOpenChange={closeDialog}
        onDisconnecting={setDisconnecting}
      />
      {importing.target ? (
        <ImportServerProjectDialog
          project={importing.target.project}
          kind={importing.target.how}
          open={importing.open}
          onOpenChange={importing.onOpenChange}
          onClosed={importing.clear}
        />
      ) : null}
    </>
  );
}
