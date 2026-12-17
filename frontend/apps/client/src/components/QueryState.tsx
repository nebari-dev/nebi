// The shared states of a page's data. The first load shows a spinner, or
// the placeholder given as loading, such as a <TableSkeleton>; a
// failure with nothing to show yet shows what failed, why (from the error
// map) and Try again; a refetch in the background keeps the content on
// screen, and a background failure with content shown keeps the content
// too (the next poll tries again).
//
//   const projects = useProjects();
//   <QueryState query={projects} what="the projects">
//     {(data) => <ProjectsTable projects={data.projects} />}
//   </QueryState>

import { ErrorState, LoadingState } from '@nebi/ui/components/state-blocks';
import type { UseQueryResult } from '@tanstack/react-query';
import type { ReactNode } from 'react';
import { errorText } from '@/lib/errors';

interface QueryStateProps<T> {
  query: Pick<
    UseQueryResult<T>,
    'data' | 'error' | 'isPending' | 'isError' | 'isFetching' | 'refetch'
  >;
  /** What is loading, for "Loading the projects" and "Couldn’t load the projects". */
  what: string;
  /** Shown on the first load in place of the spinner. */
  loading?: ReactNode;
  children: (data: T) => ReactNode;
}

export function QueryState<T>({
  query,
  what,
  loading,
  children,
}: QueryStateProps<T>) {
  if (query.data !== undefined) return <>{children(query.data)}</>;
  if (query.isError) {
    return (
      <ErrorState
        title={`Couldn’t load ${what}`}
        description={errorText(query.error)}
        onRetry={() => void query.refetch()}
        retrying={query.isFetching}
      />
    );
  }
  return loading ?? <LoadingState label={`Loading ${what}`} />;
}

/** The spinner a lazily loaded page shows while its code loads. */
export function PageLoading() {
  return <LoadingState label="Loading" />;
}
