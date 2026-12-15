import { Banner } from '@nebi/ui/components/banner';
import { RoleBadge } from '@nebi/ui/components/sharing/RoleBadge';
import {
  EmptyState,
  ErrorState,
  LoadingState,
} from '@nebi/ui/components/state-blocks';
import { Button } from '@nebi/ui/components/ui/button';
import { ROLE_LABELS } from '@nebi/ui/lib/roles';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';

describe('EmptyState', () => {
  it('shows a titled section with its text and actions', () => {
    render(
      <EmptyState
        title="No projects yet"
        description="Create a project locally, or bring one in from your team’s server or a registry."
        actions={<Button>New project</Button>}
      />,
    );
    expect(
      screen.getByRole('region', { name: 'No projects yet' }),
    ).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 2 })).toHaveTextContent(
      'No projects yet',
    );
    expect(screen.getByRole('button', { name: 'New project' })).toBeVisible();
  });
});

describe('LoadingState', () => {
  it('is a labelled spinner', () => {
    render(<LoadingState label="Loading projects" />);
    expect(
      screen.getByRole('status', { name: 'Loading projects' }),
    ).toBeInTheDocument();
  });
});

describe('ErrorState', () => {
  it('is a destructive alert with the reason and a retry', async () => {
    const onRetry = vi.fn();
    render(
      <ErrorState
        title="Couldn’t load the projects"
        description="Nebi stopped answering."
        onRetry={onRetry}
      />,
    );
    const alert = screen.getByRole('alert');
    expect(alert).toHaveAttribute('data-variant', 'destructive');
    expect(alert).toHaveTextContent('Couldn’t load the projects');
    expect(alert).toHaveTextContent('Nebi stopped answering.');
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(onRetry).toHaveBeenCalledOnce();
  });

  it('has no retry without onRetry', () => {
    render(<ErrorState title="Couldn’t load" />);
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });
});

describe('Banner', () => {
  it('is an alert for warnings and a status for info', () => {
    render(
      <>
        <Banner
          variant="warning"
          title="Tags differ from the server"
          description="Choose which tags to keep."
          action={<Button size="xs">Choose</Button>}
        />
        <Banner variant="info" title="Installing" />
      </>,
    );
    const warning = screen.getByRole('alert');
    expect(warning).toHaveAttribute('data-variant', 'warning');
    expect(warning).toHaveTextContent('Choose which tags to keep.');
    expect(screen.getByRole('button', { name: 'Choose' })).toBeVisible();
    const info = screen.getByRole('status');
    expect(info).toHaveAttribute('data-variant', 'info');
    expect(info).toHaveClass('bg-info');
  });
});

describe('RoleBadge', () => {
  it('says Owner, Can edit and Can view', () => {
    expect(ROLE_LABELS).toEqual({
      owner: 'Owner',
      edit: 'Can edit',
      view: 'Can view',
    });
    render(
      <>
        <RoleBadge role="owner" />
        <RoleBadge role="edit" />
        <RoleBadge role="view" />
      </>,
    );
    expect(screen.getByText('Owner')).toBeInTheDocument();
    expect(screen.getByText('Can edit')).toBeInTheDocument();
    expect(screen.getByText('Can view')).toBeInTheDocument();
  });
});
