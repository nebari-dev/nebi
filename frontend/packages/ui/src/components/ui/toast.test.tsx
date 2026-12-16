import {
  createToastManager,
  Toaster,
} from '@nebi/ui/components/ui/toast';
import { act, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';

describe('Toaster', () => {
  it('shows each variant in the "Notifications" region, with its action and Dismiss', async () => {
    const manager = createToastManager();
    const onAction = vi.fn();
    render(<Toaster toastManager={manager} />);
    const region = screen.getByRole('region', { name: 'Notifications' });

    act(() => {
      manager.add({
        type: 'success',
        title: 'Version installed',
        description: 'Ready to use on this machine.',
      });
      manager.add({
        type: 'loading',
        title: 'Installing',
        actionProps: { children: 'Cancel', onClick: onAction },
      });
      manager.add({ type: 'error', title: 'Version couldn’t install' });
      manager.add({ type: 'info', title: 'Nothing new on the server' });
    });

    const toasts = Array.from(
      region.querySelectorAll<HTMLElement>('[data-slot="toast"]'),
    );
    expect(toasts.map((t) => t.getAttribute('data-variant'))).toEqual(
      expect.arrayContaining(['success', 'loading', 'error', 'info']),
    );
    const loading = toasts.find(
      (t) => t.getAttribute('data-variant') === 'loading',
    ) as HTMLElement;
    expect(loading).toHaveAttribute('aria-busy', 'true');
    await userEvent.click(
      within(loading).getByRole('button', { name: 'Cancel', hidden: true }),
    );
    expect(onAction).toHaveBeenCalledOnce();
    expect(
      within(loading).getByRole('button', { name: 'Dismiss', hidden: true }),
    ).toBeInTheDocument();
  });
});
