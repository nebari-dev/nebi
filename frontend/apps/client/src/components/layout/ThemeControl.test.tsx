// The theme control of the top bar, as the prototype has it
// (screens/x53-theme-menu): the button shows the chosen theme's icon (the
// monitor for System, as the prototype's own button does), and the menu
// stores the choice in local storage (assumption 41 of
// https://github.com/nebari-dev/nebi/issues/740).
import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { THEME_KEY } from '@/lib/preferences';
import { renderApp } from '@/test/render';

// The first test of a file also waits for the page's code.
const slow = { timeout: 5000 };

function themeIcon() {
  const button = screen.getByRole('button', { name: 'Theme' });
  return button.querySelector('svg')?.getAttribute('class') ?? '';
}

describe('the theme control', () => {
  it('shows the monitor while the theme follows the system', async () => {
    renderApp('/projects');
    await screen.findByRole('heading', { name: 'No projects yet' }, slow);
    expect(themeIcon()).toContain('lucide-monitor');
  });

  it('shows the sun or the moon for a chosen theme', async () => {
    window.localStorage.setItem(THEME_KEY, 'dark');
    renderApp('/projects');
    await screen.findByRole('heading', { name: 'No projects yet' }, slow);
    expect(themeIcon()).toContain('lucide-moon');
    expect(document.documentElement).toHaveClass('dark');
  });

  it('offers Light, Dark and System, and stores the choice', async () => {
    window.localStorage.setItem(THEME_KEY, 'light');
    const { user } = renderApp('/projects');
    await screen.findByRole('heading', { name: 'No projects yet' }, slow);
    expect(themeIcon()).toContain('lucide-sun');
    await user.click(screen.getByRole('button', { name: 'Theme' }));
    const menu = await screen.findByRole('menu');
    expect(menu).toHaveTextContent(/^Theme/);
    const group = within(menu).getByRole('group', { name: 'Theme' });
    const modes = within(group).getAllByRole('menuitemradio');
    expect(modes.map((mode) => mode.getAttribute('aria-label'))).toEqual([
      'Light mode',
      'Dark mode',
      'System mode',
    ]);
    expect(modes[0]).toHaveAttribute('aria-checked', 'true');

    await user.click(modes[1] as HTMLElement);
    await waitFor(() =>
      expect(window.localStorage.getItem(THEME_KEY)).toBe('dark'),
    );
    expect(document.documentElement).toHaveClass('dark');
    // The menu stays open, as the prototype's does.
    expect(screen.getByRole('menu')).toBeInTheDocument();

    await user.click(modes[2] as HTMLElement);
    await waitFor(() =>
      expect(window.localStorage.getItem(THEME_KEY)).toBe('system'),
    );
    expect(themeIcon()).toContain('lucide-monitor');
  });
});
