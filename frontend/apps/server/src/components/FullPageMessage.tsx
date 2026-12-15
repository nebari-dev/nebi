import { Button } from '@nebi/ui/components/ui/button';
import { Spinner } from '@nebi/ui/components/ui/spinner';

interface FullPageMessageProps {
  title: string;
  description?: string;
  /** Shows a spinner: the page is waiting for something. */
  busy?: boolean;
  action?: { label: string; onClick: () => void };
}

/** A message that fills the page, for the moments before the app has a frame. */
export function FullPageMessage({
  title,
  description,
  busy,
  action,
}: FullPageMessageProps) {
  return (
    <main className="flex min-h-screen flex-col items-center justify-center gap-3 bg-canvas px-6 text-center">
      {busy ? <Spinner size="lg" label={title} /> : null}
      <h1
        className={busy ? 'sr-only' : 'font-semibold text-foreground text-lg'}
      >
        {title}
      </h1>
      {description ? (
        <p className="max-w-md text-muted-foreground text-sm">{description}</p>
      ) : null}
      {action ? (
        <Button variant="secondary" onClick={action.onClick}>
          {action.label}
        </Button>
      ) : null}
    </main>
  );
}
