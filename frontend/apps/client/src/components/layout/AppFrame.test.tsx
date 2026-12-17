import { act, fireEvent, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { renderApp } from '@/test/render';

describe('the app frame', () => {
  it('is fixed to the viewport; the page scrolls under the top bar', async () => {
    renderApp('/projects');
    const bar = await screen.findByRole('banner');
    const page = await screen.findByRole('main');
    const scroller = page.closest('[data-slot="page-scroller"]');
    expect(scroller).not.toBeNull();
    expect(scroller).toHaveClass('min-h-0', 'flex-1', 'overflow-y-auto');
    // The top bar is outside what scrolls.
    expect(scroller?.contains(bar)).toBe(false);
    const frame = scroller?.parentElement;
    expect(frame).toHaveClass('h-dvh', 'overflow-hidden');
    expect(frame?.contains(bar)).toBe(true);
  });

  it('starts each new page at the top of the scroller', async () => {
    const scrollTo = vi.fn();
    const original = Element.prototype.scrollTo;
    Element.prototype.scrollTo = scrollTo;
    try {
      const { router } = renderApp('/projects');
      await screen.findByRole('main');
      scrollTo.mockClear();
      await act(() => router.navigate('/jobs'));
      // Once the page is there: the last one stays while its code loads.
      await waitFor(() => expect(scrollTo).toHaveBeenCalledWith(0, 0));
      const scroller = document.querySelector('[data-slot="page-scroller"]');
      expect(scrollTo.mock.contexts).toContain(scroller);
    } finally {
      Element.prototype.scrollTo = original;
    }
  });

  it('goes back to where a page was left', async () => {
    const original = Element.prototype.scrollTo;
    Element.prototype.scrollTo = function (this: Element, ...args: unknown[]) {
      this.scrollTop = args[1] as number;
    } as typeof original;
    try {
      const { router } = renderApp('/projects');
      await screen.findByRole('heading', { level: 1, name: 'Projects' });
      const scroller = document.querySelector(
        '[data-slot="page-scroller"]',
      ) as HTMLElement;
      scroller.scrollTop = 240;
      fireEvent.scroll(scroller);
      await act(() => router.navigate('/registries'));
      await screen.findByRole('heading', { level: 1, name: 'Registries' });
      expect(scroller.scrollTop).toBe(0);
      await act(() => router.navigate(-1));
      await screen.findByRole('heading', { level: 1, name: 'Projects' });
      expect(scroller.scrollTop).toBe(240);
    } finally {
      Element.prototype.scrollTo = original;
    }
  });
});
