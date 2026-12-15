import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { createMemoryRouter, Link, RouterProvider } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { UnsavedChangesDialog } from '@/components/UnsavedChangesDialog';
import { useUnsavedChangesGuard } from './useUnsavedChangesGuard';

/** A page with a form that guards its changes. */
export function Form() {
  const [dirty, setDirty] = useState(false);
  const guard = useUnsavedChangesGuard(dirty);
  return (
    <main>
      <h1>Form</h1>
      <button type="button" onClick={() => setDirty(true)}>
        Edit
      </button>
      <Link to="/elsewhere">Leave</Link>
      <UnsavedChangesDialog
        guard={guard}
        title="Discard new project?"
        description="Any filled data will be discarded."
      />
    </main>
  );
}

function setup() {
  const router = createMemoryRouter(
    [
      { path: '/form', element: <Form /> },
      { path: '/elsewhere', element: <h1>Elsewhere</h1> },
    ],
    { initialEntries: ['/start', '/form'], initialIndex: 1 },
  );
  render(<RouterProvider router={router} />);
  return { router, user: userEvent.setup() };
}

describe('useUnsavedChangesGuard', () => {
  it('lets a clean page go', async () => {
    const { user } = setup();
    await user.click(screen.getByRole('link', { name: 'Leave' }));
    expect(
      await screen.findByRole('heading', { name: 'Elsewhere' }),
    ).toBeInTheDocument();
  });

  it('asks before leaving with changes: Go back stays, Discard leaves', async () => {
    const { user } = setup();
    await user.click(screen.getByRole('button', { name: 'Edit' }));
    await user.click(screen.getByRole('link', { name: 'Leave' }));
    const dialog = await screen.findByRole('dialog', {
      name: 'Discard new project?',
    });
    expect(dialog).toHaveTextContent('Any filled data will be discarded.');
    await user.click(screen.getByRole('button', { name: 'Go back' }));
    expect(screen.getByRole('heading', { name: 'Form' })).toBeInTheDocument();

    await user.click(screen.getByRole('link', { name: 'Leave' }));
    await screen.findByRole('dialog');
    await user.click(screen.getByRole('button', { name: 'Discard' }));
    expect(
      await screen.findByRole('heading', { name: 'Elsewhere' }),
    ).toBeInTheDocument();
  });

  it('holds the back button too', async () => {
    const { user, router } = setup();
    await user.click(screen.getByRole('button', { name: 'Edit' }));
    await router.navigate(-1);
    expect(await screen.findByRole('dialog')).toBeInTheDocument();
    expect(router.state.location.pathname).toBe('/form');
  });

  it('asks the browser before the tab closes, only with changes', async () => {
    const { user } = setup();
    const clean = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(clean);
    expect(clean.defaultPrevented).toBe(false);
    await user.click(screen.getByRole('button', { name: 'Edit' }));
    const dirty = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(dirty);
    expect(dirty.defaultPrevented).toBe(true);
  });
});
