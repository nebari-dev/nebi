// "Environment specification" of a version (screens/c11, x12-project-
// all-resolved-tab, x15-project-search-packages): Files, the channels and
// platforms, and the packages, Specified (the version's pixi.toml) and All
// Resolved (its pixi.lock, per platform). Download sizes follow the rule
// of https://github.com/nebari-dev/nebi/issues/736: a size pixi.lock does
// not record is "Unknown", never 0, and a total over such sizes is a lower
// bound.
import { TableSkeleton } from '@nebi/ui/components/loading-skeletons';
import { ErrorState } from '@nebi/ui/components/state-blocks';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@nebi/ui/components/ui/select';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@nebi/ui/components/ui/table';
import {
  Tabs,
  TabsIndicator,
  TabsList,
  TabsPanel,
  TabsTab,
} from '@nebi/ui/components/ui/tabs';
import { formatBytes } from '@nebi/ui/lib/format-bytes';
import { cn } from '@nebi/ui/lib/utils';
import { useState } from 'react';
import type { VersionPackages, VersionSpec } from '@/api/versions';
import { useMachinePlatform } from '@/hooks/useSystem';
import { useVersionPackages, useVersionSpec } from '@/hooks/useVersions';
import { errorText } from '@/lib/errors';
import { FilesMenu } from './FilesMenu';
import { channelName, type PageVersion } from './model';
import { SpecSkeleton } from './ProjectSkeleton';
import {
  DEFAULT_PACKAGES_VIEW,
  type PackagesView,
  useProjectPageState,
} from './store';
import { SearchBox } from './ui';

interface EnvironmentSpecProps {
  projectId: string;
  projectPath: string;
  version: PageVersion;
}

export function EnvironmentSpec({
  projectId,
  projectPath,
  version,
}: EnvironmentSpecProps) {
  // A version on the server only is read from this machine's copy of the
  // server's line, as every file endpoint and compare do, so it shows its
  // packages and files like any other (files_not_fetched until a refresh
  // has fetched them).
  const spec = useVersionSpec(projectId, version.id);
  return (
    <section
      aria-labelledby="environment-specification"
      className="flex flex-col gap-4"
    >
      <div className="flex items-center justify-between">
        <h3
          id="environment-specification"
          className="font-semibold text-base text-foreground leading-5"
        >
          Environment specification
        </h3>
        <FilesMenu
          projectId={projectId}
          version={version}
          projectPath={projectPath}
        />
      </div>
      {spec.data ? (
        <SpecBody projectId={projectId} version={version} spec={spec.data} />
      ) : spec.isError ? (
        <ErrorState
          title="Couldn’t load the specification"
          description={errorText(spec.error)}
          onRetry={() => void spec.refetch()}
          retrying={spec.isFetching}
        />
      ) : (
        <SpecSkeleton />
      )}
    </section>
  );
}

function SpecBody({
  projectId,
  version,
  spec,
}: {
  projectId: string;
  version: PageVersion;
  spec: VersionSpec;
}) {
  const channels = (spec.channels ?? []).map((c) => c.name).filter(Boolean);
  const platforms = spec.platforms ?? [];
  const unread = spec.unread_tables ?? [];
  return (
    <>
      <dl className="grid grid-cols-[88px_1fr] gap-x-1.5 gap-y-2 text-sm">
        <dt className="text-muted-foreground">Channels</dt>
        <dd className="text-foreground">{channels.join(', ') || 'None'}</dd>
        <dt className="text-muted-foreground">Platforms</dt>
        <dd className="text-foreground">{platforms.join(', ') || 'None'}</dd>
      </dl>
      {unread.length > 0 ? (
        <p className="text-muted-foreground-strong text-sm">
          Not shown here: {unread.join(', ')}. View pixi.toml to see{' '}
          {unread.length === 1 ? 'it' : 'them'}.
        </p>
      ) : null}
      <Packages projectId={projectId} version={version} spec={spec} />
    </>
  );
}

/** The packages of one environment and platform of a version's lock. */
function lockedFor(
  data: VersionPackages | undefined,
  platform: string | undefined,
) {
  const groups = data?.packages ?? [];
  const environment = groups.some((g) => g.environment === 'default')
    ? 'default'
    : groups[0]?.environment;
  return groups.find(
    (g) =>
      g.environment === environment && (!platform || g.platform === platform),
  );
}

const LOCKED_COLUMNS = ['Name', 'Version', 'Channel', 'Download size'].map(
  (label) => ({ label }),
);

function Packages({
  projectId,
  version,
  spec,
}: {
  projectId: string;
  version: PageVersion;
  spec: VersionSpec;
}) {
  const platforms = spec.platforms ?? [];
  const { tab, platform: chosen } = useProjectPageState(
    (s) => s.packagesView[projectId] ?? DEFAULT_PACKAGES_VIEW,
  );
  const setView = useProjectPageState((s) => s.setPackagesView);
  const [search, setSearch] = useState('');
  // All Resolved opens on this machine's platform when the version has
  // it, named so, as the prototype's (screens/x12). Nothing is read until
  // the machine's platform is known, so the first read is the right one.
  const machine = useMachinePlatform();
  const platformText = (p: string) =>
    p === machine ? `${p} · this machine` : p;
  const platform = [chosen, machine, ...platforms].find(
    (p) => !!p && platforms.includes(p),
  );
  const packages = useVersionPackages(
    projectId,
    version.id,
    platform,
    machine !== undefined,
    true,
  );
  // While another platform is read, the packages of the last one stay.
  const stale = packages.isPlaceholderData;
  const locked = lockedFor(packages.data, stale ? undefined : platform);
  const lockedPackages = locked?.packages ?? [];
  const deps = spec.dependencies ?? [];
  const q = search.trim().toLowerCase();
  const shownDeps = deps.filter((d) =>
    (d.name ?? '').toLowerCase().includes(q),
  );
  const shownLocked = lockedPackages.filter((p) =>
    (p.name ?? '').toLowerCase().includes(q),
  );
  const resolved = new Map(
    lockedPackages.map((p) => [`${p.kind ?? 'conda'}:${p.name}`, p.version]),
  );
  const lockError = packages.isError ? (
    <ErrorState
      title="Couldn’t load the resolved packages"
      description={errorText(packages.error)}
      onRetry={() => void packages.refetch()}
      retrying={packages.isFetching}
    />
  ) : null;

  return (
    <div className="flex flex-col gap-2">
      <h4 className="font-semibold text-base text-foreground leading-5">
        Packages
      </h4>
      <Tabs
        value={tab}
        onValueChange={(value) =>
          setView(projectId, { tab: value as PackagesView['tab'] })
        }
      >
        <div className="flex items-end justify-between gap-2 border-border border-b pb-1.5">
          <TabsList variant="underline" className="border-0">
            <TabsTab value="specified">Specified ({deps.length})</TabsTab>
            <TabsTab value="resolved">
              All Resolved ({packages.data ? lockedPackages.length : '…'})
            </TabsTab>
            <TabsIndicator className="motion-safe:transition-[left,width] motion-safe:duration-(--duration-base) motion-safe:ease-(--ease-emphasized)" />
          </TabsList>
          <div className="flex items-center gap-2">
            <SearchBox
              label="Search packages"
              value={search}
              onChange={setSearch}
              className="w-60"
            />
            {tab === 'resolved' && platforms.length > 0 ? (
              <Select
                value={platform}
                onValueChange={(value) =>
                  value && setView(projectId, { platform: value as string })
                }
              >
                <SelectTrigger className="w-auto" aria-label="Platform">
                  {/* As wide as the widest platform, whichever is chosen. */}
                  <span className="grid text-left">
                    {platforms.map((p) => (
                      <span
                        key={p}
                        aria-hidden="true"
                        className="invisible col-start-1 row-start-1 whitespace-nowrap"
                      >
                        {platformText(p)}
                      </span>
                    ))}
                    <SelectValue className="col-start-1 row-start-1 whitespace-nowrap">
                      {(value: string) => platformText(value)}
                    </SelectValue>
                  </span>
                </SelectTrigger>
                <SelectContent className="w-auto min-w-(--anchor-width)">
                  {platforms.map((p) => (
                    <SelectItem key={p} value={p}>
                      {platformText(p)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            ) : null}
          </div>
        </div>
        <TabsPanel value="specified" className="pt-1.5">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Name</TableHead>
                <TableHead>Version constraint</TableHead>
                <TableHead>Resolved version</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {shownDeps.map((d) => (
                <TableRow key={`${d.kind}:${d.name}`}>
                  <TableCell className="h-10 py-2">
                    {d.name}
                    {d.kind === 'pypi' ? (
                      <span className="text-muted-foreground"> (pypi)</span>
                    ) : null}
                  </TableCell>
                  <TableCell className="h-10 py-2">
                    {d.version || d.spec || '*'}
                  </TableCell>
                  <TableCell className="h-10 py-2">
                    {resolved.get(`${d.kind ?? 'conda'}:${d.name}`) ?? (
                      <span className="text-muted-foreground">
                        {packages.data
                          ? 'Not resolved'
                          : packages.isError
                            ? 'Unknown'
                            : '…'}
                      </span>
                    )}
                  </TableCell>
                </TableRow>
              ))}
              {shownDeps.length === 0 ? (
                <NoMatch cols={3} query={search} />
              ) : null}
            </TableBody>
          </Table>
        </TabsPanel>
        <TabsPanel value="resolved" className="flex flex-col gap-2 pt-1.5">
          {lockError}
          {packages.data ? (
            <div
              aria-busy={stale || undefined}
              className={cn(
                'flex flex-col gap-2 motion-safe:transition-opacity motion-safe:duration-(--duration-base)',
                // Not for a read that ends at once.
                stale && 'opacity-50 delay-150',
              )}
            >
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Name</TableHead>
                    <TableHead>Version</TableHead>
                    <TableHead>Channel</TableHead>
                    <TableHead>Download size</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {shownLocked.map((p) => (
                    <TableRow key={`${p.kind}:${p.name}:${p.location}`}>
                      <TableCell className="h-10 py-2">{p.name}</TableCell>
                      <TableCell className="h-10 py-2">{p.version}</TableCell>
                      <TableCell className="h-10 py-2">
                        {channelName(p)}
                      </TableCell>
                      <TableCell className="h-10 py-2">
                        {formatBytes(p.size) ?? (
                          <span className="text-muted-foreground">
                            Unknown
                            <span className="sr-only">
                              : pixi.lock doesn’t record its size
                            </span>
                          </span>
                        )}
                      </TableCell>
                    </TableRow>
                  ))}
                  {shownLocked.length === 0 ? (
                    q ? (
                      <NoMatch cols={4} query={search} />
                    ) : (
                      <TableRow>
                        <TableCell
                          colSpan={4}
                          className="h-20 text-center text-muted-foreground"
                        >
                          No packages for {platform}.
                        </TableCell>
                      </TableRow>
                    )
                  ) : null}
                </TableBody>
              </Table>
              {locked ? <DownloadTotal group={locked} /> : null}
            </div>
          ) : packages.isError ? null : (
            <TableSkeleton
              label="Loading the resolved packages"
              columns={LOCKED_COLUMNS}
            />
          )}
        </TabsPanel>
      </Tabs>
    </div>
  );
}

type LockedGroup = NonNullable<VersionPackages['packages']>[number];

/**
 * The download size of a platform, by the rule of issue 736: every size
 * known gives "Download size: 212 MB"; some unknown gives "At least 212 MB"
 * and how many have no recorded size; none known says it is not recorded.
 */
export function DownloadTotal({ group }: { group: LockedGroup }) {
  const count = group.packages?.length ?? 0;
  const unknown = group.unknown_sizes ?? 0;
  if (count === 0) return null;
  const known = formatBytes(group.download_size);
  let text: string;
  if (unknown >= count || known === null) {
    text = 'Download size: not recorded in pixi.lock.';
  } else if (unknown > 0 || group.download_size_is_lower_bound) {
    text = `Download size: at least ${known}. ${unknown} of ${count} packages have no recorded size.`;
  } else {
    text = `Download size: ${known}.`;
  }
  return <p className="text-muted-foreground-strong text-sm">{text}</p>;
}

function NoMatch({ cols, query }: { cols: number; query: string }) {
  return (
    <TableRow>
      <TableCell
        colSpan={cols}
        className="h-20 text-center text-muted-foreground"
      >
        No packages match “{query.trim()}”.
      </TableCell>
    </TableRow>
  );
}
