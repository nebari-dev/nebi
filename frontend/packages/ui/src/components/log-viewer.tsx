// The log viewer (assumption 29 of
// https://github.com/nebari-dev/nebi/issues/740): a job's log as its page
// shows it, with a search over the text it is given (assumption 28), the
// count of matching lines, each match marked, and a note for a log whose
// start was not kept or that has no line yet. It draws the text it is
// given: the app reads the log and passes the actions of the toolbar
// (Copy and Download).
import { Input } from '@nebi/ui/components/ui/input';
import { formatBytes } from '@nebi/ui/lib/format-bytes';
import { Search } from 'lucide-react';
import { Fragment, type ReactNode, useState } from 'react';

/**
 * Where the log's job is, as far as the log is concerned: waiting to run
 * (it has written nothing yet), streaming (it is still writing), or ended
 * (the log is all there is).
 */
type LogProgress = 'waiting' | 'streaming' | 'ended';

interface LogViewerProps {
  /** The log as read so far. */
  text: string;
  /** Bytes the log dropped at its start: it keeps its last 1 MiB. */
  skippedBytes?: number;
  progress: LogProgress;
  /** The buttons at the end of the toolbar, such as Copy and Download. */
  actions?: ReactNode;
}

/** The lines of a log; a log with no text has none. */
function logLines(text: string): string[] {
  return text === '' ? [] : text.replace(/\n$/, '').split('\n');
}

/**
 * The matcher of a search, ignoring case, or null for an empty one. It finds
 * a match in the line itself rather than in a lowercased copy, so its
 * offsets are the line's own: lowercasing can change a line's length.
 */
function searchMatcher(search: string): RegExp | null {
  const query = search.trim();
  if (!query) return null;
  return new RegExp(query.replace(/[\\^$.*+?()[\]{}|/]/g, '\\$&'), 'giu');
}

export function LogViewer({
  text,
  skippedBytes = 0,
  progress,
  actions,
}: LogViewerProps) {
  const [search, setSearch] = useState('');
  const matcher = searchMatcher(search);
  const lines = logLines(text);
  // search ignores the matcher's global flag and its lastIndex.
  const matches = matcher
    ? lines.filter((line) => line.search(matcher) !== -1).length
    : 0;
  const empty = lines.length === 0;

  return (
    <>
      <div className="flex items-center gap-3">
        <div className="relative w-80">
          <Search
            className="pointer-events-none absolute top-1/2 left-3 z-10 size-[18px] -translate-y-1/2 text-muted-foreground"
            aria-hidden="true"
          />
          <Input
            type="search"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            placeholder="Search logs"
            aria-label="Search logs"
            className="pl-9"
          />
        </div>
        {matcher ? (
          <span className="text-muted-foreground text-sm" role="status">
            {matches === 0
              ? 'No matching lines'
              : matches === 1
                ? '1 matching line'
                : `${matches} matching lines`}
          </span>
        ) : null}
        <span className="flex-1" />
        {actions}
      </div>
      <div className="flex flex-col gap-3 rounded-md border border-border bg-card px-4 py-3 font-mono text-card-foreground text-xs leading-4">
        {skippedBytes > 0 ? (
          <p className="text-muted-foreground">
            The first {formatBytes(skippedBytes)} of this log aren’t kept: Nebi
            keeps the last 1 MiB of a job’s output.
          </p>
        ) : null}
        {!empty ? (
          <pre
            role="log"
            aria-label="Job log"
            className="whitespace-pre-wrap break-words font-mono text-xs"
          >
            {lines.map((line, index) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: a log line is its position; lines are only ever added at the end.
              <Fragment key={index}>
                <Highlighted line={line} matcher={matcher} />
                {'\n'}
              </Fragment>
            ))}
          </pre>
        ) : progress === 'waiting' ? (
          <p className="text-muted-foreground">
            Waiting to start. The log appears once the job runs.
          </p>
        ) : progress === 'ended' ? (
          <p className="text-muted-foreground">
            This job wrote nothing to its log.
          </p>
        ) : null}
        {progress === 'streaming' ? (
          <p className="flex items-center gap-2 text-muted-foreground">
            <span
              className="size-1.5 rounded-full bg-success-foreground motion-safe:animate-pulse"
              aria-hidden="true"
            />
            Streaming: job in progress
          </p>
        ) : null}
      </div>
    </>
  );
}

/** The line with each match of the search marked. */
function Highlighted({
  line,
  matcher,
}: {
  line: string;
  matcher: RegExp | null;
}) {
  if (!matcher) return <>{line}</>;
  const parts: ReactNode[] = [];
  let from = 0;
  // matchAll runs a copy of the matcher, so the lines do not share its state.
  for (const match of line.matchAll(matcher)) {
    const at = match.index;
    parts.push(line.slice(from, at));
    parts.push(
      <mark key={at} className="rounded-sm bg-warning text-warning-foreground">
        {match[0]}
      </mark>,
    );
    from = at + match[0].length;
  }
  parts.push(line.slice(from));
  return <>{parts}</>;
}
