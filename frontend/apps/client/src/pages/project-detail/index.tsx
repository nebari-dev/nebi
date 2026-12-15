// A project's page, /projects/:id, and the page of one of its versions,
// /projects/:id/versions/:version, which is the same page with that
// version selected (screens/c11, c12): the header, the versions rail and
// the selected version's details. Without a version in the URL the
// installed version is selected, else the latest.
//
// The parts that other parts of https://github.com/nebari-dev/nebi/issues/740
// and https://github.com/nebari-dev/nebi/issues/742 build are slots, in
// ./slots/{publish,sync,compare,share}: each takes IDs only.
import { ErrorState, LoadingState } from '@nebi/ui/components/state-blocks';
import { Button } from '@nebi/ui/components/ui/button';
import { Link, useParams } from 'react-router-dom';
import { ApiError } from '@/api/errors';
import type { ProjectDetail } from '@/api/types';
import { DetailPage } from '@/components/layout/PageHeading';
import { useProject } from '@/hooks/useProjects';
import { useProjectSync } from '@/hooks/useSync';
import { useVersions } from '@/hooks/useVersions';
import { errorText } from '@/lib/errors';
import {
  dashedTags,
  defaultVersion,
  findVersion,
  isLinked,
  type PageVersion,
  withIds,
} from './model';
import { ProjectHeader } from './ProjectHeader';
import { PushRequest } from './PushRequest';
import { useProjectPageState } from './store';
import { Breadcrumb } from './ui';
import { VersionDetail } from './VersionDetail';
import { VersionsRail } from './VersionsRail';

export function Component() {
  const { id = '', version: ref } = useParams();
  const project = useProject(id);
  if (project.data)
    return <ProjectPage project={project.data} versionRef={ref} />;
  if (project.isError) {
    const notFound =
      project.error instanceof ApiError && project.error.code === 'not_found';
    return (
      <DetailPage>
        <Breadcrumb items={[['Projects', '/projects'], ['Project']]} />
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
  return <LoadingState label="Loading the project" />;
}

function ProjectPage({
  project,
  versionRef,
}: {
  project: ProjectDetail;
  versionRef: string | undefined;
}) {
  const id = project.id ?? '';
  const versionsQuery = useVersions(id);
  const linked = isLinked(project);
  const sync = useProjectSync(id, linked);
  const install = useProjectPageState((s) => s.installs[id]);
  const versions = withIds(versionsQuery.data?.versions);
  const selected = versionRef
    ? findVersion(versions, versionRef)
    : defaultVersion(versions, project);
  const dashed = dashedTags(linked ? sync.data : undefined, versions);
  // A new project's first install names no version yet: the newest.
  const installingId =
    project.state === 'installing' && install?.jobId === project.job_id
      ? install?.versionId || project.latest_version_id
      : undefined;

  return (
    <main className="flex min-h-[560px] flex-1 flex-col gap-6 px-9 pt-9">
      <ProjectHeader project={project} />
      <PushRequest projectId={id} versionIds={versions.map((v) => v.id)} />
      {versionsQuery.data ? (
        <div className="flex min-h-0 flex-1 items-stretch gap-4">
          <VersionsRail
            projectId={id}
            versions={versions}
            selectedId={selected?.id}
            installingId={installingId}
            dashed={dashed}
            linked={linked}
          />
          <div aria-hidden="true" className="w-px shrink-0 bg-border" />
          <div className="-mr-9 -ml-1 flex min-w-0 flex-1 overflow-y-auto pr-9 pb-9 pl-1">
            {selected ? (
              <VersionDetail
                key={selected.id}
                project={project}
                version={selected}
                versions={versions}
                dashed={dashed}
              />
            ) : (
              <NoVersion
                projectId={id}
                versionRef={versionRef}
                versions={versions}
              />
            )}
          </div>
        </div>
      ) : versionsQuery.isError ? (
        <ErrorState
          title="Couldn’t load the versions"
          description={errorText(versionsQuery.error)}
          onRetry={() => void versionsQuery.refetch()}
          retrying={versionsQuery.isFetching}
        />
      ) : (
        <LoadingState label="Loading the versions" />
      )}
    </main>
  );
}

/** The URL names a version this project does not have, or it has none. */
function NoVersion({
  projectId,
  versionRef,
  versions,
}: {
  projectId: string;
  versionRef: string | undefined;
  versions: PageVersion[];
}) {
  if (versions.length === 0) {
    return (
      <p className="text-muted-foreground-strong text-sm">
        This project has no versions yet.
      </p>
    );
  }
  return (
    <div className="flex flex-col gap-3">
      <h2 className="font-semibold text-foreground text-xl leading-7">
        Version not found
      </h2>
      <p className="text-muted-foreground-strong text-sm">
        This project has no version “{versionRef}”. It was deleted, or the link
        is wrong.
      </p>
      <Button
        variant="secondary"
        size="sm"
        className="w-fit"
        render={<Link to={`/projects/${projectId}`} />}
      >
        Show the project’s versions
      </Button>
    </div>
  );
}
