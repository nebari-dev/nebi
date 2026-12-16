import { render, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import type { AuthContextValue } from '@/auth/context';
import { HOME } from '@/lib/returnTo';
import AuthCallback from './AuthCallback';

const navigate = vi.fn();

vi.mock('react-router-dom', async (importOriginal) => ({
  ...(await importOriginal<typeof import('react-router-dom')>()),
  useNavigate: () => navigate,
}));

vi.mock('@/auth/context', () => ({
  useAuth: (): Partial<AuthContextValue> => ({
    config: { type: 'oidc' } as AuthContextValue['config'],
    completeSignIn: () => Promise.resolve('/refused'),
  }),
}));

describe('AuthCallback', () => {
  it('goes home when the router refuses the page to go back to', async () => {
    navigate.mockImplementation((to: string) => {
      if (to === '/refused') throw new Error('refused');
    });
    render(
      <MemoryRouter>
        <AuthCallback />
      </MemoryRouter>,
    );
    await waitFor(() =>
      expect(navigate).toHaveBeenLastCalledWith(HOME, { replace: true }),
    );
    expect(navigate).toHaveBeenCalledWith('/refused', { replace: true });
  });
});
