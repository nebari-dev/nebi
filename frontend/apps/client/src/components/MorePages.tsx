// The end of a list read one page at a time (the Jobs page and the Server
// page): the next page loads as it comes into view.
import { Button } from '@nebi/ui/components/ui/button';
import { useEffect, useRef } from 'react';

/**
 * The end of the list: while the API has more pages, the next one loads
 * as this comes into view, and "Load more" does the same by keyboard.
 */
export function MorePages({
  hasMore,
  loading,
  onMore,
}: {
  hasMore: boolean;
  loading: boolean;
  onMore: () => void;
}) {
  const marker = useRef<HTMLDivElement>(null);
  const onMoreRef = useRef(onMore);
  onMoreRef.current = onMore;
  useEffect(() => {
    const element = marker.current;
    if (!hasMore || loading || !element) return;
    if (typeof IntersectionObserver === 'undefined') return;
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) onMoreRef.current();
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, [hasMore, loading]);
  if (!hasMore) return null;
  return (
    <div ref={marker} className="flex items-center justify-end">
      <Button variant="outline" size="sm" loading={loading} onClick={onMore}>
        Load more
      </Button>
    </div>
  );
}
