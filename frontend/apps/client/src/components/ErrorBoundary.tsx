import { Button } from '@nebi/ui/components/ui/button';
import { Component, type ErrorInfo, type ReactNode } from 'react';

interface ErrorBoundaryProps {
  children: ReactNode;
  /** A new value clears the error, so what failed is tried again. */
  resetKey?: string;
}

interface ErrorBoundaryState {
  error: Error | null;
}

/** Shows a message, in place of the page, when rendering it throws. */
export class ErrorBoundary extends Component<
  ErrorBoundaryProps,
  ErrorBoundaryState
> {
  state: ErrorBoundaryState = { error: null };

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return { error };
  }

  componentDidUpdate(previous: ErrorBoundaryProps): void {
    if (this.state.error && previous.resetKey !== this.props.resetKey) {
      this.setState({ error: null });
    }
  }

  componentDidCatch(error: Error, info: ErrorInfo): void {
    console.error('The page failed to render', error, info.componentStack);
  }

  render() {
    if (!this.state.error) return this.props.children;
    return <PageFailed />;
  }
}

/** The page that replaces one that failed to render or to load its code. */
export function PageFailed() {
  return (
    <main className="flex flex-col gap-5 px-12 py-12">
      <div role="alert" className="flex flex-col gap-2">
        <h1 className="font-bold text-3xl text-foreground">
          Something went wrong
        </h1>
        <p className="text-base text-muted-foreground">
          This page could not be shown. Reload the page to try again.
        </p>
      </div>
      <div>
        <Button variant="secondary" onClick={() => window.location.reload()}>
          Reload
        </Button>
      </div>
    </main>
  );
}
