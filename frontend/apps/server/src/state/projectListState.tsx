import { type ReactNode, useMemo, useState } from 'react';
import { DEFAULT_SORT, type SortState } from '@/lib/projectList';
import { ProjectListStateContext } from './projectListContext';

/**
 * The search and the sort of the project list. They last while the window
 * is open, so leaving the list and coming back finds it as it was, and a
 * reload forgets them: they are neither in the URL nor stored
 * (https://github.com/nebari-dev/nebi/issues/745, assumption 14, which
 * applies the rule to the server project search too). Mounted once, above
 * the routes.
 */
export function ProjectListStateProvider({
  children,
}: {
  children: ReactNode;
}) {
  const [query, setQuery] = useState('');
  const [sort, setSort] = useState<SortState>(DEFAULT_SORT);
  const value = useMemo(
    () => ({ query, setQuery, sort, setSort }),
    [query, sort],
  );
  return (
    <ProjectListStateContext.Provider value={value}>
      {children}
    </ProjectListStateContext.Provider>
  );
}
