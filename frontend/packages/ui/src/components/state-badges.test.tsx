import {
  InstalledBadge,
  InstallFailedBadge,
  InstallingBadge,
  JobStatusBadge,
  NeedsAttention,
  PublishedBadge,
  SyncMarker,
  TagBadge,
} from '@nebi/ui/components/state-badges';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';

describe('state badges', () => {
  it('shows the install states in the prototype’s colours', () => {
    render(
      <>
        <InstalledBadge />
        <InstallingBadge />
        <PublishedBadge />
      </>,
    );
    expect(screen.getByText('Installed')).toHaveClass('bg-success');
    expect(screen.getByText('Installing')).toHaveClass('bg-info');
    expect(
      screen.getByRole('status', { name: 'Installing' }),
    ).toBeInTheDocument();
    expect(screen.getByText('Published')).toHaveAttribute(
      'data-variant',
      'secondary',
    );
  });

  it('makes "Install failed" a link when given one', () => {
    render(<InstallFailedBadge render={<a href="/jobs/1" />} />);
    const link = screen.getByRole('link', { name: 'Install failed' });
    expect(link).toHaveAttribute('href', '/jobs/1');
    expect(link).toHaveAttribute('data-variant', 'destructive');
  });

  it('says why a project needs attention in a tooltip', async () => {
    render(
      <NeedsAttention reason="Out of sync with churn_model on the server." />,
    );
    const trigger = screen.getByText('Needs attention');
    await userEvent.hover(trigger);
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'Out of sync with churn_model on the server.',
    );
  });

  it('dashes a tag whose change waits, with its tooltip and a text alternative', async () => {
    render(
      <>
        <TagBadge name="stable" />
        <TagBadge
          name="prod"
          pending="Not pushed. The server doesn’t have prod."
        />
      </>,
    );
    expect(screen.getByText('stable').parentElement).not.toHaveClass(
      'border-dashed',
    );
    const prod = screen.getByText('prod').parentElement as HTMLElement;
    expect(prod).toHaveClass('border-dashed');
    expect(prod).toHaveTextContent('prod (differs from the server)');
    await userEvent.hover(prod);
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'Not pushed. The server doesn’t have prod.',
    );
  });

  it('names each job status as the prototype does', () => {
    render(
      <>
        <JobStatusBadge status="pending" />
        <JobStatusBadge status="running" />
        <JobStatusBadge status="completed" />
        <JobStatusBadge status="failed" />
        <JobStatusBadge status="cancelled" />
      </>,
    );
    expect(screen.getByText('Queued')).toHaveAttribute(
      'data-variant',
      'outline',
    );
    expect(screen.getByText('Running')).toHaveClass('bg-info');
    expect(screen.getByText('Succeeded')).toHaveClass('bg-success');
    expect(screen.getByText('Failed')).toHaveAttribute(
      'data-variant',
      'destructive',
    );
    expect(screen.getByText('Cancelled')).toHaveClass('bg-muted');
  });

  it('writes the sync markers of a version', () => {
    render(
      <>
        <SyncMarker kind="not-pushed" />
        <SyncMarker kind="cannot-push-yet" />
        <SyncMarker kind="server-only" />
        <SyncMarker kind="on-server" />
      </>,
    );
    for (const text of [
      'Not pushed',
      'Can’t push yet',
      'Not downloaded',
      'On the server',
    ]) {
      expect(screen.getByText(text)).toBeInTheDocument();
    }
  });
});
