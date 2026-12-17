// The blocks a page shows in place of its content: empty, loading for the
// first time, and failed. Presentational only: the text comes in as props
// (an app maps an error to its words), the retry goes out as an event.
import { Banner } from '@nebi/ui/components/banner';
import { Button } from '@nebi/ui/components/ui/button';
import { Spinner } from '@nebi/ui/components/ui/spinner';
import { cn } from '@nebi/ui/lib/utils';
import { RotateCw, TriangleAlert } from 'lucide-react';
import { type ReactNode, useId } from 'react';

interface EmptyStateProps {
  title: string;
  description?: ReactNode;
  /** The buttons under the text, such as "New project". */
  actions?: ReactNode;
  className?: string;
}

/**
 * Nothing to list yet, as the prototype's "No projects yet": a centred
 * title, a line under it and the actions, 80px below the page header.
 */
export function EmptyState({
  title,
  description,
  actions,
  className,
}: EmptyStateProps) {
  const id = useId();
  return (
    <section
      aria-labelledby={id}
      className={cn(
        'mt-20 flex flex-col items-center gap-3 text-center',
        className,
      )}
    >
      <h2 id={id} className="font-semibold text-foreground text-xl leading-7">
        {title}
      </h2>
      {description ? (
        <p className="max-w-xl text-muted-foreground-strong text-sm">
          {description}
        </p>
      ) : null}
      {actions ? (
        <div className="mt-2 flex flex-wrap justify-center gap-2">
          {actions}
        </div>
      ) : null}
    </section>
  );
}

interface LoadingStateProps {
  /** What is loading, for screen readers: "Loading projects". */
  label?: string;
  className?: string;
}

/**
 * Loading for the first time: a spinner where the content goes, shown only
 * when the load takes a moment. For a page or a table, use the skeletons of
 * ./loading-skeletons.
 */
export function LoadingState({
  label = 'Loading',
  className,
}: LoadingStateProps) {
  return (
    <div
      data-slot="loading-state"
      className={cn(
        'delayed-appear mt-20 flex justify-center text-muted-foreground',
        className,
      )}
    >
      <Spinner size="lg" label={label} />
    </div>
  );
}

interface ErrorStateProps {
  /** What failed: "Couldn’t load the projects". */
  title: string;
  /** Why, in the user's words: the app's error text for the error. */
  description?: ReactNode;
  /** Called by "Try again". Without it there is no button. */
  onRetry?: () => void;
  /** Whether a retry is running. */
  retrying?: boolean;
  className?: string;
}

/**
 * Failed: a destructive banner with what failed, why, and "Try again", as
 * the prototype's "This version couldn’t install" banner.
 */
export function ErrorState({
  title,
  description,
  onRetry,
  retrying,
  className,
}: ErrorStateProps) {
  return (
    <Banner
      variant="destructive"
      icon={<TriangleAlert aria-hidden="true" />}
      title={title}
      description={description}
      className={className}
      action={
        onRetry ? (
          <Button
            variant="secondary"
            size="xs"
            loading={retrying}
            onClick={onRetry}
          >
            <RotateCw aria-hidden="true" />
            Try again
          </Button>
        ) : undefined
      }
    />
  );
}
