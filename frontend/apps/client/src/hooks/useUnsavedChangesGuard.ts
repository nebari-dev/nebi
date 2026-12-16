// Guards unsaved changes: in-app navigation and the back button are held
// for <UnsavedChangesDialog>, and closing or reloading the tab gets the
// browser's own question.
//
//   const guard = useUnsavedChangesGuard(form.isDirty);
//   …
//   <UnsavedChangesDialog guard={guard} />
import { useEffect } from 'react';
import { type Blocker, useBlocker } from 'react-router-dom';

export interface UnsavedChangesGuard {
  /** Whether a navigation waits for the user's answer. */
  asking: boolean;
  /** Leave, losing the changes. */
  leave: () => void;
  /** Stay on the page. */
  stay: () => void;
  blocker: Blocker;
}

export function useUnsavedChangesGuard(dirty: boolean): UnsavedChangesGuard {
  const blocker = useBlocker(
    ({ currentLocation, nextLocation }) =>
      dirty &&
      (currentLocation.pathname !== nextLocation.pathname ||
        currentLocation.search !== nextLocation.search),
  );

  useEffect(() => {
    if (!dirty) return;
    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault();
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, [dirty]);

  return {
    asking: blocker.state === 'blocked',
    leave: () => blocker.proceed?.(),
    stay: () => blocker.reset?.(),
    blocker,
  };
}
