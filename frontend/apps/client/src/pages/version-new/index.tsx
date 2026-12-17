// A new version of a project (/projects/:id/versions/new?from=<version>),
// as the prototype's (screens/c16-create-new-version,
// x63-new-version-toml-editor, c17-version-just-created): it starts from
// a version (the latest when the URL names none), edits its platforms and
// packages in the form or its pixi.toml in the editor, and needs a
// description. Leaving with changes asks first ("Discard new version?").
import { DetailSkeleton } from '@nebi/ui/components/loading-skeletons';
import { ErrorState } from '@nebi/ui/components/state-blocks';
import { useRef } from 'react';
import { useParams, useSearchParams } from 'react-router-dom';
import type { ProjectDetail } from '@/api/types';
import { DetailPage } from '@/components/layout/PageHeading';
import { useProject } from '@/hooks/useProjects';
import {
  useVersionFile,
  useVersionSpec,
  useVersions,
} from '@/hooks/useVersions';
import { errorText } from '@/lib/errors';
import {
  findVersion,
  type PageVersion,
  withIds,
} from '../project-detail/model';
import { Breadcrumb } from '../project-detail/ui';
import { NewVersionForm } from './NewVersionForm';

type Crumbs = [string, string?][];

function Failed({
  crumbs,
  title,
  description,
  onRetry,
  retrying,
}: {
  crumbs: Crumbs;
  title: string;
  description: string;
  onRetry?: () => void;
  retrying?: boolean;
}) {
  return (
    <DetailPage>
      <Breadcrumb items={crumbs} />
      <ErrorState
        title={title}
        description={description}
        onRetry={onRetry}
        retrying={retrying}
      />
    </DetailPage>
  );
}

export function Component() {
  const { id = '' } = useParams();
  const [search] = useSearchParams();
  const project = useProject(id);
  const versions = useVersions(id);
  const list = withIds(versions.data?.versions);
  const from = search.get('from');
  // With no ?from, the page starts from the newest version as it was when
  // the page opened, and keeps it: a version recorded meanwhile, the
  // page's own create among them, must not swap the form for a new one
  // (which would drop the create's answer, and the page would stay).
  const startedFrom = useRef<string | undefined>(undefined);
  if (!from && !startedFrom.current && project.data?.latest_version_id) {
    startedFrom.current = project.data.latest_version_id;
  }
  const crumbs: Crumbs = [
    ['Projects', '/projects'],
    [project.data?.name ?? 'Project', `/projects/${id}`],
    ['New version'],
  ];
  if (project.data && versions.data) {
    const source = from
      ? findVersion(list, from)
      : list.find((v) => v.id === startedFrom.current);
    if (!source || source.sync_state === 'server_only') {
      return (
        <Failed
          crumbs={crumbs}
          title="Version not found"
          description={
            source
              ? 'That version is only on the server. Pull it first.'
              : `This project has no version “${from ?? 'latest'}” to start from.`
          }
        />
      );
    }
    return (
      <WithSource
        project={project.data}
        versions={list}
        source={source}
        crumbs={crumbs}
      />
    );
  }
  const failed = project.isError ? project : versions.isError ? versions : null;
  if (failed) {
    return (
      <Failed
        crumbs={crumbs}
        title={
          failed === project
            ? 'Couldn’t load the project'
            : 'Couldn’t load the versions'
        }
        description={errorText(failed.error)}
        onRetry={() => void failed.refetch()}
        retrying={failed.isFetching}
      />
    );
  }
  return (
    <DetailPage>
      <DetailSkeleton label="Loading the project" />
    </DetailPage>
  );
}

/** Loads the specification and pixi.toml of the version to start from. */
function WithSource({
  project,
  versions,
  source,
  crumbs,
}: {
  project: ProjectDetail;
  versions: PageVersion[];
  source: PageVersion;
  crumbs: Crumbs;
}) {
  const id = project.id ?? '';
  const spec = useVersionSpec(id, source.id);
  const toml = useVersionFile(id, source.id, 'pixi.toml');
  if (spec.data && toml.data !== undefined) {
    return (
      <NewVersionForm
        key={source.id}
        project={project}
        versions={versions}
        source={source}
        spec={spec.data}
        manifest={toml.data}
      />
    );
  }
  const failed = spec.isError ? spec : toml.isError ? toml : null;
  if (failed) {
    return (
      <Failed
        crumbs={crumbs}
        title="Couldn’t load the version to start from"
        description={errorText(failed.error)}
        onRetry={() => void failed.refetch()}
        retrying={failed.isFetching}
      />
    );
  }
  return (
    <DetailPage>
      <DetailSkeleton label="Loading the version" />
    </DetailPage>
  );
}
