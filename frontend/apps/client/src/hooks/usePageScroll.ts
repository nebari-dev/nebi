import { type RefObject, useLayoutEffect, useRef } from 'react';
import { useLocation, useNavigationType } from 'react-router-dom';

/**
 * Where the page scroller is on each new page: at the top, or, on Back and
 * Forward, where that page was left. page names the page of the location
 * (pageOf in lib/page.ts): moving within a page leaves the scroller alone.
 * The positions last while the window is open. Returns the scroller's
 * onScroll.
 */
export function usePageScroll(
  scroller: RefObject<HTMLElement | null>,
  page: string,
) {
  const { key } = useLocation();
  const type = useNavigationType();
  const positions = useRef(new Map<string, number>());
  const current = useRef(key);
  const shown = useRef(page);
  useLayoutEffect(() => {
    current.current = key;
    const element = scroller.current;
    if (!element) return;
    if (shown.current === page) {
      positions.current.set(key, element.scrollTop);
      return;
    }
    shown.current = page;
    const top = type === 'POP' ? (positions.current.get(key) ?? 0) : 0;
    element.scrollTo?.(0, top);
  }, [key, page, type, scroller]);
  return () => {
    if (scroller.current) {
      positions.current.set(current.current, scroller.current.scrollTop);
    }
  };
}
