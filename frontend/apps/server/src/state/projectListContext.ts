import { createContext, useContext } from 'react';
import type { SortState } from '@/lib/projectList';

export interface ProjectListState {
  query: string;
  setQuery: (query: string) => void;
  sort: SortState;
  setSort: (sort: SortState) => void;
}

export const ProjectListStateContext = createContext<ProjectListState | null>(
  null,
);

/** The project list's search and sort (ProjectListStateProvider). */
export function useProjectListState(): ProjectListState {
  const value = useContext(ProjectListStateContext);
  if (!value) {
    throw new Error(
      'useProjectListState must be used within a ProjectListStateProvider',
    );
  }
  return value;
}
