// Comparing two versions of a project, /projects/:id/compare (part 9 of
// https://github.com/nebari-dev/nebi/issues/740, the screen of
// https://github.com/nebari-dev/nebi/issues/741). Prototype:
// screens/c18-compare-versions, x23-compare-base-picker,
// x24-compare-to-picker, x25-compare-from-toolbar-v5.
//
// The header and the card are the prototype's: "Compare versions" with
// "Exit Compare", the Base and Compare to pickers (every version, also one
// on the server only, labelled installed, latest on server, not
// downloaded, not pushed), the summary of the requested changes, and the
// side-by-side table of the requested packages. What the prototype lacks
// and the issue asks for is built in its language under the table: the
// channels and platforms added and removed, the note that the pixi.toml
// files differ in what is not compared, and the resolved packages of the
// chosen platform with their counts and the change in download size by
// the rule of https://github.com/nebari-dev/nebi/issues/736. A lock that
// cannot be read is said next to the side it belongs to.
//
// Which versions are compared, the platform and where Exit goes are in
// the URL (./url.ts). The diff is GET /projects/{id}/compare's; the
// to side's specification and both sides' resolved packages only fill in
// the unchanged rows and the resolved version of each requested package.
import { Banner } from '@nebi/ui/components/banner';
import { DetailSkeleton } from '@nebi/ui/components/loading-skeletons';
import { PackageDiffTable } from '@nebi/ui/components/package-diff-table';
import { ErrorState, LoadingState } from '@nebi/ui/components/state-blocks';
import { Button } from '@nebi/ui/components/ui/button';
import { Card } from '@nebi/ui/components/ui/card';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@nebi/ui/components/ui/select';
import { DIFF_CHANGE_TEXT } from '@nebi/ui/lib/package-diff';
import { versionName } from '@nebi/ui/lib/version-name';
import { X } from 'lucide-react';
import { type ReactNode, useId } from 'react';
import {
  Link,
  useNavigate,
  useParams,
  useSearchParams,
} from 'react-router-dom';
import { ApiError } from '@/api/errors';
import type { ProjectDetail } from '@/api/types';
import { DetailPage } from '@/components/layout/PageHeading';
import { useCompare } from '@/hooks/useCompare';
import { useProject } from '@/hooks/useProjects';
import { useVersionSpec, useVersions } from '@/hooks/useVersions';
import { errorText } from '@/lib/errors';
import { isLinked, type PageVersion, withIds } from '../project-detail/model';
import { Breadcrumb } from '../project-detail/ui';
import { useSidePackages } from './hooks';
import {
  comparedPlatforms,
  countsText,
  defaultPair,
  lockProblemText,
  noDifferences,
  type PlatformChanges,
  requestedRows,
  resolvedRows,
  resolvedVersions,
  sizeChangeText,
  type VersionComparison,
  versionFromParam,
  versionLabel,
} from './model';
import { exitUrl } from './url';

export function Component() {
  const { id = '' } = useParams();
  const project = useProject(id);
  // Read with the project, not after it.
  const versions = useVersions(id);
  if (project.data) {
    return <ComparePage project={project.data} versionsQuery={versions} />;
  }
  if (project.isError) {
    const notFound =
      project.error instanceof ApiError && project.error.code === 'not_found';
    return (
      <DetailPage>
        <Breadcrumb items={[['Projects', '/projects'], ['Compare versions']]} />
        {notFound ? (
          <div className="flex flex-col gap-3">
            <h1 className="font-bold text-3xl text-foreground">
              Project not found
            </h1>
            <p className="text-muted-foreground-strong text-sm">
              It was deleted, or the link is wrong.
            </p>
            <Button
              variant="secondary"
              size="sm"
              className="w-fit"
              render={<Link to="/projects" />}
            >
              Back to projects
            </Button>
          </div>
        ) : (
          <ErrorState
            title="Couldn’t load the project"
            description={errorText(project.error)}
            onRetry={() => void project.refetch()}
            retrying={project.isFetching}
          />
        )}
      </DetailPage>
    );
  }
  return (
    <DetailPage>
      <DetailSkeleton label="Loading the project" />
    </DetailPage>
  );
}

function ComparePage({
  project,
  versionsQuery,
}: {
  project: ProjectDetail;
  versionsQuery: ReturnType<typeof useVersions>;
}) {
  const id = project.id ?? '';
  const [params, setParams] = useSearchParams();
  const navigate = useNavigate();
  const versions = withIds(versionsQuery.data?.versions);
  const linked = isLinked(project);

  const from = versionFromParam(versions, params.get('from')) ?? undefined;
  const defaults = defaultPair(versions, from);
  const baseParam = versionFromParam(versions, params.get('base'));
  const toParam = versionFromParam(versions, params.get('to'));
  const base = baseParam === null ? defaults.base : baseParam;
  const to = toParam === null ? defaults.to : toParam;
  const unknownRef =
    baseParam === undefined
      ? params.get('base')
      : toParam === undefined
        ? params.get('to')
        : null;

  const label = (v: PageVersion) => versionLabel(v, linked);
  const choose = (side: 'base' | 'to', versionId: string) => {
    const next = new URLSearchParams(params);
    next.set('base', side === 'base' ? versionId : (base?.id ?? ''));
    next.set('to', side === 'to' ? versionId : (to?.id ?? ''));
    setParams(next, { replace: true });
  };
  const setPlatform = (platform: string) => {
    const next = new URLSearchParams(params);
    next.set('platform', platform);
    setParams(next, { replace: true });
  };

  const comparison = useCompare(id, {
    base: base?.id ?? '',
    to: to?.id ?? '',
  });
  const platforms = comparedPlatforms(comparison.data);
  const platformParam = params.get('platform');
  const platform =
    platformParam && platforms.includes(platformParam)
      ? platformParam
      : platforms[0];

  return (
    <DetailPage>
      <header className="flex flex-col gap-1.5">
        <Breadcrumb
          items={[
            ['Projects', '/projects'],
            [project.name ?? 'Project', `/projects/${id}`],
            ['Compare versions'],
          ]}
        />
        <h1 className="font-bold text-3xl text-foreground">{project.name}</h1>
        <p className="text-muted-foreground text-sm">{project.path}</p>
      </header>
      <Card className="gap-4 p-4">
        <div className="flex items-start justify-between gap-4">
          <h2 className="font-semibold text-foreground text-xl leading-7">
            Compare versions
          </h2>
          <Button
            variant="outline"
            size="sm"
            onClick={() => navigate(exitUrl(id, params))}
          >
            Exit Compare
            <X aria-hidden="true" />
          </Button>
        </div>
        <div className="flex flex-wrap items-center gap-3 rounded-md bg-muted p-2">
          <VersionPicker
            label="Base"
            value={base?.id}
            versions={versions}
            format={label}
            onChange={(v) => choose('base', v)}
          />
          <VersionPicker
            label="Compare to"
            value={to?.id}
            versions={versions}
            format={label}
            onChange={(v) => choose('to', v)}
          />
          {platforms.length > 0 ? (
            <PlatformPicker
              value={platform}
              platforms={platforms}
              onChange={setPlatform}
            />
          ) : null}
          {comparison.data && !unknownRef ? (
            <Summary comparison={comparison.data} />
          ) : null}
        </div>
        {versionsQuery.isError ? (
          <ErrorState
            title="Couldn’t load the versions"
            description={errorText(versionsQuery.error)}
            onRetry={() => void versionsQuery.refetch()}
            retrying={versionsQuery.isFetching}
          />
        ) : !versionsQuery.data ? (
          <LoadingState label="Loading the versions" />
        ) : versions.length === 0 ? (
          <p className="text-muted-foreground-strong text-sm">
            This project has no versions yet.
          </p>
        ) : unknownRef ? (
          <p className="text-muted-foreground-strong text-sm">
            This project has no version “{unknownRef}”. It was deleted, or the
            link is wrong. Choose the versions to compare above.
          </p>
        ) : comparison.isError ? (
          <ErrorState
            title="Couldn’t compare these versions"
            description={compareErrorText(comparison.error)}
            onRetry={() => void comparison.refetch()}
            retrying={comparison.isFetching}
          />
        ) : comparison.data && base && to ? (
          <CompareBody
            projectId={id}
            comparison={comparison.data}
            base={base}
            to={to}
            baseTitle={label(base)}
            toTitle={label(to)}
            platform={platform}
          />
        ) : (
          <LoadingState label="Comparing the versions" />
        )}
      </Card>
    </DetailPage>
  );
}

/**
 * Why the comparison was refused, from the error map. invalid_request and
 * invalid_parameter are about a field there, and this page has none: a
 * version a URL names too briefly (fewer than 4 characters of its ID) or
 * not at all.
 */
function compareErrorText(error: unknown): string {
  if (error instanceof ApiError && error.code === 'invalid_request') {
    return 'Name each version by a tag, its full ID or at least 4 characters of its ID.';
  }
  if (error instanceof ApiError && error.code === 'invalid_parameter') {
    return 'Choose the two versions to compare.';
  }
  return errorText(error);
}

/** A version picker of the toolbar, as the prototype's. */
function VersionPicker({
  label,
  value,
  versions,
  format,
  onChange,
}: {
  label: string;
  value: string | undefined;
  versions: PageVersion[];
  format: (v: PageVersion) => string;
  onChange: (id: string) => void;
}) {
  const byId = new Map(versions.map((v) => [v.id, v]));
  return (
    <ToolbarField label={label}>
      <Select
        value={value ?? null}
        onValueChange={(v) => v != null && onChange(v as string)}
      >
        <SelectTrigger
          className="min-h-7 w-auto bg-background py-1 font-medium text-xs"
          aria-label={label}
        >
          <SelectValue placeholder="Choose a version">
            {(v: string | null) => {
              const version = v ? byId.get(v) : undefined;
              return version ? format(version) : 'Choose a version';
            }}
          </SelectValue>
        </SelectTrigger>
        <SelectContent align="start" className="min-w-48">
          {versions.map((v) => (
            <SelectItem key={v.id} value={v.id}>
              {format(v)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </ToolbarField>
  );
}

/** The platform of the resolved packages: not in the prototype. */
function PlatformPicker({
  value,
  platforms,
  onChange,
}: {
  value: string | undefined;
  platforms: string[];
  onChange: (platform: string) => void;
}) {
  return (
    <ToolbarField label="Platform">
      <Select
        value={value ?? null}
        onValueChange={(v) => v != null && onChange(v as string)}
      >
        <SelectTrigger
          className="min-h-7 w-auto bg-background py-1 font-medium text-xs"
          aria-label="Platform"
        >
          <SelectValue />
        </SelectTrigger>
        <SelectContent align="start" className="min-w-36">
          {platforms.map((p) => (
            <SelectItem key={p} value={p}>
              {p}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </ToolbarField>
  );
}

function ToolbarField({
  label,
  children,
}: {
  label: string;
  children: ReactNode;
}) {
  return (
    // biome-ignore lint/a11y/noLabelWithoutControl: the control is the select's trigger inside, named by its aria-label, as the prototype has it.
    <label className="flex items-center gap-3">
      <span className="text-muted-foreground-strong text-xs leading-4">
        {label}
      </span>
      {children}
    </label>
  );
}

/**
 * The summary of the requested changes, as the prototype's: +added,
 * −removed, ~changed, or "No changes" when nothing at all differs.
 */
function Summary({ comparison }: { comparison: VersionComparison }) {
  const counts = comparison.requested?.counts ?? {};
  return (
    // biome-ignore lint/a11y/useSemanticElements: a named group of three counts, not form controls; the prototype names it "Summary of changes".
    <div
      role="group"
      className="ml-auto flex items-center gap-2 font-medium text-sm leading-5"
      aria-label="Summary of changes"
    >
      {noDifferences(comparison) ? (
        <span className="text-muted-foreground-strong">No changes</span>
      ) : (
        <>
          <span className={DIFF_CHANGE_TEXT.added} title="Added">
            +{counts.added ?? 0}
          </span>
          {/* The dark theme's red on bg-muted is 4.44:1, under 4.5:1;
              a touch lighter is not. */}
          <span
            className={`${DIFF_CHANGE_TEXT.removed} dark:text-[color-mix(in_oklab,var(--destructive-foreground)_85%,white)]`}
            title="Removed"
          >
            −{counts.removed ?? 0}
          </span>
          <span className={DIFF_CHANGE_TEXT.changed} title="Changed">
            ~{counts.changed ?? 0}
          </span>
        </>
      )}
    </div>
  );
}

function CompareBody({
  projectId,
  comparison,
  base,
  to,
  baseTitle,
  toTitle,
  platform,
}: {
  projectId: string;
  comparison: VersionComparison;
  base: PageVersion;
  to: PageVersion;
  baseTitle: string;
  toTitle: string;
  platform: string | undefined;
}) {
  const problems = comparison.resolved?.problems ?? {};
  const toSpec = useVersionSpec(projectId, to.id);
  const basePackages = useSidePackages(
    projectId,
    base.id,
    platform,
    !problems.base,
  );
  const toPackages = useSidePackages(projectId, to.id, platform, !problems.to);
  const waiting =
    toSpec.isPending ||
    (basePackages.isPending && basePackages.fetchStatus !== 'idle') ||
    (toPackages.isPending && toPackages.fetchStatus !== 'idle');

  if (toSpec.isError) {
    return (
      <ErrorState
        title="Couldn’t load the requested packages"
        description={errorText(toSpec.error)}
        onRetry={() => void toSpec.refetch()}
        retrying={toSpec.isFetching}
      />
    );
  }
  if (waiting) return <LoadingState label="Comparing the versions" />;

  const requested = comparison.requested ?? {};
  const rows = requestedRows(
    requested,
    toSpec.data,
    resolvedVersions(basePackages.data, platform),
    resolvedVersions(toPackages.data, platform),
  );
  return (
    <>
      <PackageDiffTable
        label={`Requested packages, ${baseTitle} compared to ${toTitle}`}
        baseTitle={baseTitle}
        toTitle={toTitle}
        rows={rows}
        empty="Neither version requests a package."
      />
      <RequestedExtras comparison={comparison} />
      <Resolved
        comparison={comparison}
        base={base}
        to={to}
        baseTitle={baseTitle}
        toTitle={toTitle}
        platform={platform}
      />
    </>
  );
}

/**
 * The channels and platforms added and removed, and the note that the two
 * pixi.toml files differ in what is not compared (assumption 20 of
 * https://github.com/nebari-dev/nebi/issues/741).
 */
function RequestedExtras({ comparison }: { comparison: VersionComparison }) {
  const r = comparison.requested ?? {};
  const lines: [string, string[], string[]][] = [
    ['Channels', r.channels_added ?? [], r.channels_removed ?? []],
    ['Platforms', r.platforms_added ?? [], r.platforms_removed ?? []],
  ];
  const shown = lines.filter(([, a, b]) => a.length + b.length > 0);
  if (shown.length === 0 && !r.other_changes) return null;
  return (
    <div className="flex flex-col gap-2">
      {shown.length > 0 ? (
        <dl className="grid grid-cols-[88px_1fr] gap-x-1.5 gap-y-2 text-sm">
          {shown.map(([name, added, removed]) => (
            <div key={name} className="contents">
              <dt className="text-muted-foreground">{name}</dt>
              <dd className="flex flex-wrap gap-x-3 font-mono text-xs leading-5">
                {added.map((c) => (
                  <span key={`+${c}`} className={DIFF_CHANGE_TEXT.added}>
                    <span className="sr-only">added </span>+{c}
                  </span>
                ))}
                {removed.map((c) => (
                  <span key={`-${c}`} className={DIFF_CHANGE_TEXT.removed}>
                    <span className="sr-only">removed </span>−{c}
                  </span>
                ))}
              </dd>
            </div>
          ))}
        </dl>
      ) : null}
      {r.other_changes ? (
        <p className="text-muted-foreground-strong text-sm">
          The pixi.toml files also differ in what isn’t compared here, such as
          another feature, an environment, per-platform dependencies, tasks or
          workspace settings. View both pixi.toml files to see it.
        </p>
      ) : null}
    </div>
  );
}

/** The resolved packages of the chosen platform. */
function Resolved({
  comparison,
  base,
  to,
  baseTitle,
  toTitle,
  platform,
}: {
  comparison: VersionComparison;
  base: PageVersion;
  to: PageVersion;
  baseTitle: string;
  toTitle: string;
  platform: string | undefined;
}) {
  const headingId = useId();
  const problems = comparison.resolved?.problems ?? {};
  const entries = (comparison.resolved?.platforms ?? []).filter(
    (pc) => pc.platform === platform,
  );
  const several = entries.length > 1;
  let body: ReactNode;
  if (problems.base || problems.to) {
    body = (
      <Banner
        variant="warning"
        title="The resolved packages aren’t compared"
        description={
          <>
            {problems.base ? (
              <span className="block">
                {lockProblemText(problems.base, versionName(base))}
              </span>
            ) : null}
            {problems.to ? (
              <span className="block">
                {lockProblemText(problems.to, versionName(to))}
              </span>
            ) : null}
            <span className="block">
              The requested packages above are still compared.
            </span>
          </>
        }
      />
    );
  } else if (entries.length === 0) {
    body = (
      <p className="text-muted-foreground-strong text-sm">
        Neither version’s pixi.lock holds a platform.
      </p>
    );
  } else {
    body = entries.map((pc) => (
      <PlatformPart
        key={`${pc.environment}/${pc.platform}`}
        pc={pc}
        environmentHeading={several}
        base={base}
        to={to}
        baseTitle={baseTitle}
        toTitle={toTitle}
      />
    ));
  }
  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-3">
      <h3
        id={headingId}
        className="font-semibold text-base text-foreground leading-5"
      >
        Resolved packages{platform ? ` on ${platform}` : ''}
      </h3>
      {body}
    </section>
  );
}

function PlatformPart({
  pc,
  environmentHeading,
  base,
  to,
  baseTitle,
  toTitle,
}: {
  pc: PlatformChanges;
  environmentHeading: boolean;
  base: PageVersion;
  to: PageVersion;
  baseTitle: string;
  toTitle: string;
}) {
  const environment = pc.environment ?? 'default';
  const where =
    environment === 'default'
      ? (pc.platform ?? '')
      : `the ${environment} environment on ${pc.platform}`;
  const rows = resolvedRows(pc);
  const counts = pc.counts ?? {};
  const differ =
    (counts.added ?? 0) + (counts.removed ?? 0) + (counts.changed ?? 0);
  let content: ReactNode;
  if (pc.status === 'added') {
    content = (
      <p className="text-muted-foreground-strong text-sm">
        Only the pixi.lock of {versionName(to)} holds {where}, so there is
        nothing to compare.
      </p>
    );
  } else if (pc.status === 'removed') {
    content = (
      <p className="text-muted-foreground-strong text-sm">
        Only the pixi.lock of {versionName(base)} holds {where}, so there is
        nothing to compare.
      </p>
    );
  } else {
    content = (
      <>
        <div className="flex flex-col gap-1 text-sm">
          <p className="text-foreground">{countsText(counts)}.</p>
          <p className="text-muted-foreground-strong">{sizeChangeText(pc)}</p>
        </div>
        {differ > 0 ? (
          <PackageDiffTable
            label={`Resolved packages on ${where}, ${baseTitle} compared to ${toTitle}`}
            baseTitle={baseTitle}
            toTitle={toTitle}
            rows={rows}
            lines={false}
          />
        ) : (
          <p className="text-muted-foreground-strong text-sm">
            No resolved package differs on {where}.
          </p>
        )}
      </>
    );
  }
  return (
    <div className="flex flex-col gap-2">
      {environmentHeading ? (
        <h4 className="font-medium text-foreground text-sm">
          Environment {environment}
        </h4>
      ) : null}
      {content}
    </div>
  );
}
