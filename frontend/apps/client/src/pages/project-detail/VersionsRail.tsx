// The versions rail of the project page (screens/c11, c13-version-row,
// x13-project-versions-hidden, x17-project-search-versions): the heading
// with Hide versions, the sync banners (part 8's slot), the search, and
// the version history with its graph gutter. Each row links to its
// version, /projects/:id/versions/:version. No version filters
// (assumption 45 of https://github.com/nebari-dev/nebi/issues/740).
import { Badge } from '@nebi/ui/components/ui/badge';
import { Button } from '@nebi/ui/components/ui/button';
import { Spinner } from '@nebi/ui/components/ui/spinner';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@nebi/ui/components/ui/tooltip';
import { cn } from '@nebi/ui/lib/utils';
import { shortId, versionName } from '@nebi/ui/lib/version-name';
import { Check, ChevronsLeft, ChevronsRight } from 'lucide-react';
import { type ReactNode, useEffect, useRef } from 'react';
import { Link } from 'react-router-dom';
import { usePrefetchVersion } from '@/hooks/usePrefetchProject';
import { useMyServerUserId } from '@/hooks/useServer';
import { rowDate } from '@/lib/dates';
import { buildGraph, type GraphNode, type Line } from './graph';
import {
  isUnpushed,
  isYours,
  matchesSearch,
  type PageVersion,
  tagsTooltip,
} from './model';
import { RowPublishedBadge } from './slots/publish/RowPublishedBadge';
import { RailBanners } from './slots/sync/RailBanners';
import { useProjectPageState } from './store';
import { Avatar, SearchBox } from './ui';

interface VersionsRailProps {
  projectId: string;
  versions: PageVersion[];
  selectedId: string | undefined;
  /** The version an install of this page runs for, for its badge. */
  installingId: string | undefined;
  /** Tag names drawn dashed, with their tooltip. */
  dashed: Map<string, string>;
  /** The project has a server link: without one, nothing is pushed. */
  linked: boolean;
}

const versionHref = (projectId: string, v: PageVersion) =>
  `/projects/${projectId}/versions/${v.id}`;

const RAIL =
  'flex min-h-0 shrink-0 flex-col gap-3 overflow-hidden motion-safe:transition-[width,margin,padding] motion-safe:duration-(--duration-base) motion-safe:ease-(--ease-standard)';

export function VersionsRail(props: VersionsRailProps) {
  const hidden = useProjectPageState((s) => s.railHidden);
  const setHidden = useProjectPageState((s) => s.setRailHidden);
  const toggle = useRef<HTMLButtonElement>(null);
  const toggled = useRef(false);
  // The toggle is a new button after a toggle: keep the focus on it.
  // biome-ignore lint/correctness/useExhaustiveDependencies: runs when the rail opens or closes.
  useEffect(() => {
    if (toggled.current) toggle.current?.focus();
  }, [hidden]);
  const label = hidden ? 'Show versions' : 'Hide versions';
  const toggleButton = (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            ref={toggle}
            variant="outline"
            size="icon-sm"
            aria-label={label}
            aria-expanded={!hidden}
            onClick={() => {
              toggled.current = true;
              setHidden(!hidden);
            }}
          />
        }
      >
        {hidden ? (
          <ChevronsRight aria-hidden="true" />
        ) : (
          <ChevronsLeft aria-hidden="true" />
        )}
      </TooltipTrigger>
      <TooltipContent side={hidden ? 'right' : 'top'}>{label}</TooltipContent>
    </Tooltip>
  );
  const graph = buildGraph(props.versions, props.linked);
  // One element in both states, so its width can ease between them.
  return (
    <aside
      aria-label="Versions"
      data-tour="rail"
      className={cn(RAIL, hidden ? 'w-8' : '-ml-9 w-[410px] pl-9')}
    >
      {hidden ? (
        <div className="flex min-h-0 w-8 flex-1 flex-col items-center gap-3">
          {toggleButton}
          <nav
            aria-label="Version history"
            className="flex min-h-0 flex-1 flex-col overflow-y-auto pb-9"
          >
            {props.versions.map((v) => (
              <Tooltip key={v.id}>
                <TooltipTrigger
                  render={
                    <Link
                      to={versionHref(props.projectId, v)}
                      aria-label={versionName(v)}
                      aria-current={
                        v.id === props.selectedId ? 'page' : undefined
                      }
                      className={cn(
                        'relative flex h-9 w-8 shrink-0 justify-center rounded-md outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring',
                        v.id === props.selectedId && 'bg-muted',
                      )}
                    />
                  }
                >
                  <Gutter node={graph.get(v.id)} className="relative" />
                </TooltipTrigger>
                <TooltipContent side="right">{versionName(v)}</TooltipContent>
              </Tooltip>
            ))}
          </nav>
        </div>
      ) : (
        <OpenRail {...props} graph={graph} toggle={toggleButton} />
      )}
    </aside>
  );
}

function OpenRail({
  projectId,
  versions,
  selectedId,
  installingId,
  dashed,
  graph,
  toggle,
}: VersionsRailProps & {
  graph: Map<string, GraphNode>;
  toggle: ReactNode;
}) {
  const search = useProjectPageState((s) => s.versionSearch[projectId] ?? '');
  const setSearch = useProjectPageState((s) => s.setVersionSearch);
  const searching = search.trim() !== '';
  const shown = versions.filter((v) => matchesSearch(v, search));
  const nav = useRef<HTMLElement>(null);
  // Also when the page selects a version itself, such as one just made.
  // biome-ignore lint/correctness/useExhaustiveDependencies: runs when another version is selected.
  useEffect(() => {
    nav.current
      ?.querySelector('[aria-current="page"]')
      ?.scrollIntoView?.({ block: 'nearest' });
  }, [selectedId]);
  return (
    <>
      <div className="flex w-[374px] flex-col gap-3">
        <div className="flex items-center justify-between">
          <h2 className="font-semibold text-base text-foreground leading-5">
            Versions
          </h2>
          {toggle}
        </div>
        <RailBanners projectId={projectId} />
        <SearchBox
          label="Search versions"
          value={search}
          onChange={(value) => setSearch(projectId, value)}
        />
      </div>
      <nav
        ref={nav}
        aria-label="Version history"
        className="-ml-9 flex min-h-0 w-[410px] flex-1 flex-col overflow-y-auto pt-1 pb-9 pl-9"
      >
        <ul className="flex flex-col">
          {shown.map((v) => {
            const node = searching ? undefined : graph.get(v.id);
            return (
              <li key={v.id} className="relative pb-1">
                {node ? (
                  <Gutter
                    node={node}
                    className={cn(
                      'absolute top-0 bottom-0',
                      node.lanes === 2 ? '-left-9' : '-left-6',
                    )}
                  />
                ) : null}
                <VersionRow
                  projectId={projectId}
                  version={v}
                  selected={v.id === selectedId}
                  installing={v.id === installingId}
                  dashed={dashed}
                />
              </li>
            );
          })}
        </ul>
        {shown.length === 0 ? (
          <p className="px-3 py-6 text-muted-foreground text-sm">
            No versions match “{search}”.
          </p>
        ) : null}
      </nav>
    </>
  );
}

/** The sync words of a row: only a version that is not on both sides. */
function rowMarker(v: PageVersion): string | null {
  if (isUnpushed(v)) return 'Not pushed';
  if (v.sync_state === 'server_only') return 'Not downloaded';
  return null;
}

function VersionRow({
  projectId,
  version: v,
  selected,
  installing,
  dashed,
}: {
  projectId: string;
  version: PageVersion;
  selected: boolean;
  installing: boolean;
  dashed: Map<string, string>;
}) {
  const tags = v.tags ?? [];
  const room = installing || v.installed ? 1 : 2;
  const visible =
    tags.length <= room ? tags : tags.slice(0, Math.max(1, room - 1));
  const more = tags.slice(visible.length);
  const marker = rowMarker(v);
  const me = useMyServerUserId();
  const prefetch = usePrefetchVersion(projectId, v.id);
  const who = isYours(v, me) ? 'You' : v.author || v.pushed_by || '';
  return (
    <Link
      to={versionHref(projectId, v)}
      aria-current={selected ? 'page' : undefined}
      {...prefetch}
      className={cn(
        'flex w-full flex-col gap-1 rounded-md border border-transparent bg-background px-3 py-2 text-left outline-none',
        'hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring',
        'motion-safe:transition-[background-color,border-color] motion-safe:duration-(--duration-fast) motion-safe:ease-(--ease-standard)',
        selected && 'border-border-strong bg-muted',
      )}
    >
      <span className="flex min-h-5 w-full items-center gap-1.5">
        <span className="min-w-0 flex-1 truncate font-medium text-foreground text-sm leading-5">
          {(v.description ?? '').trim()}
        </span>
        {visible.map((tag) => (
          <RowTag
            key={tag}
            name={tag}
            tooltip={tagsTooltip(tags.length > 1 ? tags : [tag])}
            pending={dashed.get(tag)}
          />
        ))}
        {more.length > 0 ? (
          <Tooltip>
            <TooltipTrigger render={<span className="shrink-0" />}>
              <Badge
                variant="outline"
                aria-label={`${more.length} more tags: ${more.join(', ')}`}
              >
                +{more.length}
              </Badge>
            </TooltipTrigger>
            <TooltipContent className="max-w-80">
              Tags: {tags.join(', ')}
            </TooltipContent>
          </Tooltip>
        ) : null}
        {installing ? (
          <Badge className="border-transparent bg-info px-1.5 text-info-foreground">
            <Spinner size="xs" className="size-3" aria-hidden="true" />
            Installing
          </Badge>
        ) : v.installed ? (
          <Badge className="border-transparent bg-success text-success-foreground">
            <Check aria-hidden="true" />
            Installed
          </Badge>
        ) : null}
      </span>
      <span className="flex min-w-0 items-center gap-1.5">
        <Avatar name={v.author || v.pushed_by} />
        {/* On the selected row's bg-muted the prototype's muted-foreground
            fails contrast: -strong passes. */}
        <span
          className={cn(
            'min-w-0 flex-1 truncate text-xs leading-4',
            selected ? 'text-muted-foreground-strong' : 'text-muted-foreground',
          )}
        >
          {[who, rowDate(v.created_at), marker].filter(Boolean).join(' · ')}
        </span>
        <RowPublishedBadge projectId={projectId} versionId={v.id} />
        <code
          className={cn(
            'font-mono text-xs',
            selected ? 'text-muted-foreground-strong' : 'text-muted-foreground',
          )}
        >
          {shortId(v.id)}
        </code>
      </span>
    </Link>
  );
}

/** A tag in a row: its tooltip names every tag of the version. */
function RowTag({
  name,
  tooltip,
  pending,
}: {
  name: string;
  tooltip: string;
  pending?: string;
}) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Badge
            variant="outline"
            className={cn(
              'max-w-24 shrink-0',
              pending && 'border-dashed border-muted-foreground',
            )}
          />
        }
      >
        <span className="truncate">{name}</span>
        {pending ? (
          <span className="sr-only"> (differs from the server)</span>
        ) : null}
      </TooltipTrigger>
      <TooltipContent className="max-w-80">{pending ?? tooltip}</TooltipContent>
    </Tooltip>
  );
}

const LANE_X = [8, 24] as const;
const JOIN_HEIGHT = 18;

function GutterLine({
  kind,
  lane,
  from,
  to,
}: {
  kind: Line;
  lane: 0 | 1;
  from: number | 'top';
  to: number | 'bottom';
}) {
  if (!kind) return null;
  const top = from === 'top' ? 0 : from;
  return (
    <span
      className={cn(
        'absolute w-0 border-l-[1.5px]',
        kind === 'dashed'
          ? 'border-primary border-dashed'
          : 'border-muted-foreground',
      )}
      style={{
        left: LANE_X[lane] - 0.75,
        top,
        bottom: to === 'bottom' ? 0 : undefined,
        height: to === 'bottom' ? undefined : to - top,
      }}
    />
  );
}

function Gutter({
  node,
  className,
}: {
  node: GraphNode | undefined;
  className?: string;
}) {
  if (!node) return null;
  const x = LANE_X[node.dotLane];
  return (
    <span
      aria-hidden="true"
      className={cn(
        'pointer-events-none block',
        node.lanes === 2 ? 'w-9' : 'w-5',
        className,
      )}
    >
      <GutterLine kind={node.above} lane={node.dotLane} from="top" to={13} />
      <GutterLine kind={node.below} lane={node.dotLane} from={23} to="bottom" />
      <GutterLine kind={node.pass} lane={1} from="top" to="bottom" />
      {node.join ? (
        <svg
          className="absolute top-0 overflow-visible"
          style={{ left: LANE_X[0] + 5 }}
          width="12"
          height={JOIN_HEIGHT}
          aria-hidden="true"
        >
          <path
            d={`M 11 0 C 11 12 8 ${JOIN_HEIGHT} 0 ${JOIN_HEIGHT}`}
            fill="none"
            className="stroke-primary"
            strokeWidth="1.5"
            strokeDasharray="3 4"
          />
        </svg>
      ) : null}
      <span
        className={cn(
          'absolute size-2.5 rounded-full',
          node.hollow
            ? 'border-2 border-primary bg-background'
            : 'bg-muted-foreground-strong',
        )}
        style={{ left: x - 5, top: 13 }}
      />
    </span>
  );
}
