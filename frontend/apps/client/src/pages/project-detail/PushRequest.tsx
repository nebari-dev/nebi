// Runs a push asked for from elsewhere: the "Push to server" of the toast
// of a created version (screens/c17) opens the version and leaves the push
// here, so it goes the way the toolbar's Push to server goes (the check,
// then the dialog it needs, or the push).
import { useEffect, useRef } from 'react';
import { useSyncActions } from '@/features/sync/hooks';
import { useProjectPageState } from './store';

export function PushRequest({
  projectId,
  versionIds,
}: {
  projectId: string;
  /** The project's versions as the page has them. */
  versionIds: string[];
}) {
  const request = useProjectPageState((s) => s.pushRequest);
  const setPushRequest = useProjectPageState((s) => s.setPushRequest);
  const actions = useSyncActions(projectId);
  const requestPushRef = useRef(actions.requestPush);
  requestPushRef.current = actions.requestPush;
  const versionId =
    request?.projectId === projectId ? request.versionId : undefined;
  const known = !!versionId && versionIds.includes(versionId);
  useEffect(() => {
    if (!versionId || !known) return;
    setPushRequest(null);
    void requestPushRef.current(versionId);
  }, [versionId, known, setPushRequest]);
  return null;
}
