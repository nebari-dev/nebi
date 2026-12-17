import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { expect, it, vi } from 'vitest';
import { ErrorBoundary } from './ErrorBoundary';

it('shows its children again once resetKey changes', () => {
  vi.spyOn(console, 'error').mockImplementation(() => {});
  const Broken = () => {
    throw new Error('boom');
  };
  const at = (resetKey: string, child: React.ReactNode) => (
    <MemoryRouter>
      <ErrorBoundary resetKey={resetKey}>{child}</ErrorBoundary>
    </MemoryRouter>
  );
  const { rerender } = render(at('/a', <Broken />));
  expect(screen.queryByText('fine')).not.toBeInTheDocument();
  rerender(at('/a', <p>fine</p>));
  expect(screen.queryByText('fine')).not.toBeInTheDocument();
  rerender(at('/b', <p>fine</p>));
  expect(screen.getByText('fine')).toBeInTheDocument();
});
