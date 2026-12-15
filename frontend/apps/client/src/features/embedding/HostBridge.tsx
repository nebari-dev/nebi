// The host bridge in the app (https://github.com/nebari-dev/nebi/issues/746,
// assumptions 20 and 24; the message is described in src/lib/hostBridge.ts).
// Mounted once, above the router. It does nothing unless the page is
// framed; framed, it reads the allowed origins from GET /capabilities,
// and only when there are some does it watch the job list and post
// nebi:job-completed to the parent for each job that completes, whoever
// started it: the UI in the frame, the host through the client API, or
// the CLI.

import { useEffect, useMemo, useRef, useState } from 'react';
import { useCapabilities } from '@/hooks/useSystem';
import {
  completionTracker,
  isFramed,
  jobCompletedMessage,
  postToHost,
  targetOrigins,
} from '@/lib/hostBridge';
import { useJobListToWatch } from './hooks';

export function HostBridge() {
  // Framed or not is fixed for the page's life.
  const [framed] = useState(() => isFramed());
  return framed ? <FramedHostBridge /> : null;
}

function FramedHostBridge() {
  const capabilities = useCapabilities();
  const allowed = capabilities.data?.allowed_origins;
  const origins = useMemo(() => targetOrigins(allowed), [allowed]);
  const enabled = origins.length > 0;
  const { data } = useJobListToWatch(enabled);
  const completed = useRef(completionTracker());

  useEffect(() => {
    if (!enabled || !data) return;
    for (const job of completed.current(data.jobs ?? [])) {
      postToHost(jobCompletedMessage(job), origins);
    }
  }, [data, enabled, origins]);

  return null;
}
