import { act, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it } from 'vitest';
import { tourSeen } from '@/lib/preferences';
import {
  projectHandlers,
  resetPageState,
} from '@/pages/project-detail/testing';
import { renderApp } from '@/test/render';
import { useTourState } from './store';
import { tourFor } from './tours';

beforeEach(() => {
  resetPageState();
  useTourState.setState({ active: null, seenChanges: 0 });
});

const slow = { timeout: 5000 };

async function openProjectPage(options = { tours: true }) {
  const view = renderApp('/projects/p-1', projectHandlers(), options);
  await screen.findByRole('heading', { level: 1, name: 'Project_1' }, slow);
  return view;
}

/** The card of the running tour. */
function card() {
  return screen.getByRole('dialog', { name: /./ });
}

describe('the tour prompt', () => {
  it('opens on the first visit to a project page; Skip closes it for good', async () => {
    const { user, view } = await openProjectPage();
    const prompt = await screen.findByRole('dialog', {
      name: 'New to Nebi projects?',
    });
    expect(prompt).toHaveTextContent(
      'Take a 1-minute tour of this page: versions, installing, sharing and publishing.',
    );
    expect(prompt).toHaveTextContent(
      'Not now? You can start it any time from Help.',
    );
    expect(
      within(prompt).getByRole('button', { name: 'Start tour' }),
    ).toBeInTheDocument();
    await user.click(within(prompt).getByRole('button', { name: 'Skip' }));
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'New to Nebi projects?' }),
      ).toBeNull(),
    );
    // The key and format the e2e suites set by hand (e2e-client/fixtures.ts).
    expect(window.localStorage.getItem('nebi:tourSeen')).toBe('project');

    // Seen: the next visit has no prompt.
    view.unmount();
    renderApp('/projects/p-1', projectHandlers(), { tours: true });
    await screen.findByRole('heading', { level: 1, name: 'Project_1' }, slow);
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(
      screen.queryByRole('dialog', { name: 'New to Nebi projects?' }),
    ).toBeNull();
  });

  it('counts as seen when closed with its close button', async () => {
    const { user } = await openProjectPage();
    const prompt = await screen.findByRole('dialog', {
      name: 'New to Nebi projects?',
    });
    await user.click(within(prompt).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(tourSeen('project')).toBe(true));
  });

  it('does not open on a page without a tour', async () => {
    renderApp('/projects', [], { tours: true });
    await screen.findByRole('heading', { name: 'No projects yet' }, slow);
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});

describe('the project page tour', () => {
  it('walks through the steps whose element is on the page, then ends at Help', async () => {
    const { user } = await openProjectPage();
    const prompt = await screen.findByRole('dialog', {
      name: 'New to Nebi projects?',
    });
    await user.click(
      within(prompt).getByRole('button', { name: 'Start tour' }),
    );

    // Share is not on offer on this page (the project is not linked), so
    // its step is left out and 5 steps count.
    const seen: string[] = [];
    for (const [title, counter] of [
      ['Every change is a new version', '1 of 5'],
      ['One version is installed at a time', '2 of 5'],
      ['Change packages with a new version', '3 of 5'],
      ['Push sends your versions to the server', '4 of 5'],
      ['Publish sends a version to a registry', '5 of 5'],
    ]) {
      const step = await screen.findByRole('dialog', { name: title });
      expect(step).toHaveTextContent(counter);
      await waitFor(() =>
        expect(
          within(step).getByRole('button', { name: 'Next' }),
        ).toHaveFocus(),
      );
      seen.push(title);
      await user.click(within(step).getByRole('button', { name: 'Next' }));
    }
    const last = await screen.findByRole('dialog', {
      name: 'Come back anytime',
    });
    expect(last).toHaveTextContent(
      'Restart this tour from Help whenever you need it.',
    );
    expect(last).not.toHaveTextContent(/of 5/);
    expect(
      within(last).getByRole('button', { name: 'End tour' }),
    ).toBeInTheDocument();
    expect(within(last).getByRole('button', { name: 'Back' })).toBeVisible();
    await user.click(within(last).getByRole('button', { name: 'Done' }));

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(tourSeen('project')).toBe(true);
    expect(screen.getByRole('button', { name: 'Help' })).toHaveFocus();
    expect(seen).not.toContain('Share gives teammates access');
  });

  it('goes back and forth with Back and the arrow keys, and Escape ends it', async () => {
    const { user } = await openProjectPage();
    await user.click(await screen.findByRole('button', { name: 'Start tour' }));
    const first = await screen.findByRole('dialog', {
      name: 'Every change is a new version',
    });
    expect(within(first).queryByRole('button', { name: 'Back' })).toBeNull();
    await user.keyboard('{ArrowRight}');
    const second = await screen.findByRole('dialog', {
      name: 'One version is installed at a time',
    });
    await user.click(within(second).getByRole('button', { name: 'Back' }));
    await screen.findByRole('dialog', {
      name: 'Every change is a new version',
    });
    await user.keyboard('{ArrowRight}{ArrowRight}{ArrowLeft}');
    await screen.findByRole('dialog', {
      name: 'One version is installed at a time',
    });
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(tourSeen('project')).toBe(true);
  });

  it('keeps Tab inside the card', async () => {
    const { user } = await openProjectPage();
    await user.click(await screen.findByRole('button', { name: 'Start tour' }));
    await user.keyboard('{ArrowRight}');
    const step = await screen.findByRole('dialog', {
      name: 'One version is installed at a time',
    });
    const next = within(step).getByRole('button', { name: 'Next' });
    await waitFor(() => expect(next).toHaveFocus());
    await user.tab();
    expect(
      within(step).getByRole('button', { name: 'End tour' }),
    ).toHaveFocus();
    await user.tab({ shift: true });
    expect(next).toHaveFocus();
  });

  it('ends when the page changes', async () => {
    const { user, router } = await openProjectPage();
    await user.click(await screen.findByRole('button', { name: 'Start tour' }));
    await screen.findByRole('dialog', {
      name: 'Every change is a new version',
    });
    await act(() => router.navigate('/projects'));
    await waitFor(() => expect(useTourState.getState().active).toBeNull());
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(tourSeen('project')).toBe(true);
  });
});

describe('the Help menu', () => {
  it('has no tour on the projects list, and Docs opens in a new tab', async () => {
    const { user } = renderApp('/projects');
    await screen.findByRole('heading', { name: 'No projects yet' }, slow);
    await user.click(screen.getByRole('button', { name: 'Help' }));
    const menu = await screen.findByRole('menu');
    const tour = within(menu).getByRole('menuitem', {
      name: 'No tour for this page yet',
    });
    expect(tour).toHaveAttribute('aria-disabled', 'true');
    const docs = within(menu).getByRole('menuitem', { name: /^Docs/ });
    expect(docs).toHaveTextContent('Docs(opens in a new tab)');
    expect(docs).toHaveAttribute('href', 'https://github.com/nebari-dev/nebi');
    expect(docs).toHaveAttribute('target', '_blank');
    expect(screen.queryByRole('button', { name: /notification/i })).toBeNull();
  });

  it('starts the page tour on a project page, even after it was seen', async () => {
    const { user } = renderApp('/projects/p-1', projectHandlers());
    await screen.findByRole('heading', { level: 1, name: 'Project_1' }, slow);
    expect(screen.queryByRole('dialog')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Help' }));
    await user.click(
      await screen.findByRole('menuitem', { name: 'Take the page tour' }),
    );
    expect(
      await screen.findByRole('dialog', {
        name: 'Every change is a new version',
      }),
    ).toHaveTextContent('1 of 5');
    expect(card()).toHaveAttribute('aria-modal', 'true');
  });
});

describe('tourFor', () => {
  it('finds the project tour on a project page and a version of it only', () => {
    expect(tourFor('/projects/p-1')?.id).toBe('project');
    expect(tourFor('/projects/p-1/versions/abc')?.id).toBe('project');
    expect(tourFor('/projects/new')).toBeUndefined();
    expect(tourFor('/projects/p-1/versions/new')).toBeUndefined();
    expect(tourFor('/projects/p-1/compare')).toBeUndefined();
    expect(tourFor('/projects')).toBeUndefined();
    expect(tourFor('/jobs')).toBeUndefined();
  });
});
