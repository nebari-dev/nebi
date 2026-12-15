// The results of a version's publishes, per registry ("Publish: after save,
// per-registry results" of the prototype's catalogue, which it lists as not
// built): a banner on the version while a publish or unpublish runs, when
// the last publish to a registry failed, and when the last unpublish
// failed, each registry with its reference and the reason in the error
// map's words. A publish that failed can be tried again or dismissed
// (forgotten); an unpublish the registry cannot do can be forgotten. It
// shows nothing when every publication is fine.
import { Banner } from '@nebi/ui/components/banner';
import { Button } from '@nebi/ui/components/ui/button';
import { Spinner } from '@nebi/ui/components/ui/spinner';
import { RotateCw, TriangleAlert } from 'lucide-react';
import { useForgetPublication } from '@/hooks/usePublications';
import { codeText, errorText } from '@/lib/errors';
import { useRetryPublish, useVersionPublications } from './hooks';
import { hostsOf, type Publication, referenceOf } from './plan';
import { useVersionSummary } from './useVersionSummary';

interface PublishResultsProps {
  projectId: string;
  versionId: string;
}

// Unpublish failures that only forgetting gets past.
const FORGET_ONLY = new Set(['unpublish_unsupported', 'registry_removed']);

const hostOf = (p: Publication) => ({ host: p.host ?? '' });

export function PublishResults({ projectId, versionId }: PublishResultsProps) {
  const { version } = useVersionSummary(projectId, versionId);
  const { publications } = useVersionPublications(
    projectId,
    version?.id ?? versionId,
  );
  const retry = useRetryPublish(projectId);
  const forget = useForgetPublication(projectId);
  if (!version) return null;

  const running = publications.filter(
    (p) => p.status === 'publishing' || p.status === 'unpublishing',
  );
  const failed = publications.filter((p) => p.status === 'failed');
  const unpublishFailed = publications.filter(
    (p) => p.status === 'published' && !!p.error_code,
  );
  const actionError = retry.error ?? forget.error;
  // One forget after another; the first refusal stops them and shows.
  const forgetAll = async (list: Publication[]) => {
    try {
      for (const p of list) await forget.mutateAsync(p.id ?? '');
    } catch {
      // forget.error holds it.
    }
  };

  return (
    <>
      {running.length > 0 ? (
        <Banner
          variant="info"
          icon={
            <Spinner
              className="size-4"
              aria-hidden="true"
              role="presentation"
            />
          }
          title={
            running.every((p) => p.status === 'publishing')
              ? `Publishing to ${hostsOf(running.map(hostOf))}…`
              : `Updating publications in ${hostsOf(running.map(hostOf))}…`
          }
          description={<References publications={running} />}
        />
      ) : null}
      {failed.length > 0 ? (
        <Banner
          variant="destructive"
          icon={<TriangleAlert aria-hidden="true" />}
          title={`Couldn’t publish to ${hostsOf(failed.map(hostOf))}`}
          description={
            <>
              <References publications={failed} withReason />
              {actionError ? <p>{errorText(actionError)}</p> : null}
            </>
          }
          action={
            <div className="flex gap-2">
              {failed.some((p) => p.registry_id) ? (
                <Button
                  variant="secondary"
                  size="xs"
                  loading={retry.isPending}
                  onClick={() =>
                    retry.mutate({
                      version,
                      publications: failed.filter((p) => p.registry_id),
                    })
                  }
                >
                  <RotateCw aria-hidden="true" />
                  Try again
                </Button>
              ) : null}
              <Button
                variant="secondary"
                size="xs"
                loading={forget.isPending}
                onClick={() => void forgetAll(failed)}
              >
                Dismiss
              </Button>
            </div>
          }
        />
      ) : null}
      {unpublishFailed.length > 0 ? (
        <Banner
          variant="warning"
          icon={<TriangleAlert aria-hidden="true" />}
          title={`Couldn’t unpublish from ${hostsOf(unpublishFailed.map(hostOf))}`}
          description={
            <>
              <References publications={unpublishFailed} withReason />
              {forget.error && failed.length === 0 ? (
                <p>{errorText(forget.error)}</p>
              ) : null}
            </>
          }
          action={
            unpublishFailed.some((p) => FORGET_ONLY.has(p.error_code ?? '')) ? (
              <Button
                variant="secondary"
                size="xs"
                loading={forget.isPending}
                onClick={() =>
                  void forgetAll(
                    unpublishFailed.filter((p) =>
                      FORGET_ONLY.has(p.error_code ?? ''),
                    ),
                  )
                }
              >
                Forget
              </Button>
            ) : undefined
          }
        />
      ) : null}
    </>
  );
}

function References({
  publications,
  withReason,
}: {
  publications: Publication[];
  withReason?: boolean;
}) {
  return (
    <ul className="flex flex-col gap-0.5">
      {publications.map((p) => (
        <li key={p.id}>
          <code className="font-mono text-xs">{referenceOf(p)}</code>
          {withReason ? `: ${codeText(p.error_code, p.error)}` : null}
        </li>
      ))}
    </ul>
  );
}
