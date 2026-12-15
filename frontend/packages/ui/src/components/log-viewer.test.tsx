import { LogViewer } from '@nebi/ui/components/log-viewer';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';

const log = () => screen.queryByRole('log', { name: 'Job log' });

describe('LogViewer', () => {
  it('shows the log line by line, and the actions it is given', () => {
    render(
      <LogViewer
        text={'Running: pixi install\nINFO done\n'}
        progress="ended"
        actions={<button type="button">Copy</button>}
      />,
    );
    expect(log()?.textContent).toBe('Running: pixi install\nINFO done\n');
    expect(screen.getByRole('button', { name: 'Copy' })).toBeVisible();
    expect(
      screen.getByRole('searchbox', { name: 'Search logs' }),
    ).toHaveAttribute('placeholder', 'Search logs');
  });

  it('counts the matching lines and marks each match, ignoring case and the spaces around the query', async () => {
    const user = userEvent.setup();
    render(
      <LogViewer
        text={'Solving env\nINFO installing numpy\nnumpy NUMPY\n'}
        progress="ended"
      />,
    );
    const search = screen.getByRole('searchbox', { name: 'Search logs' });
    await user.type(search, '  NumPy ');
    expect(screen.getByRole('status')).toHaveTextContent('2 matching lines');
    const marks = Array.from(log()?.querySelectorAll('mark') ?? []);
    expect(marks.map((m) => m.textContent)).toEqual([
      'numpy',
      'numpy',
      'NUMPY',
    ]);
    expect(marks[0]).toHaveClass('bg-warning', 'text-warning-foreground');
    // The text itself is unchanged.
    expect(log()?.textContent).toBe(
      'Solving env\nINFO installing numpy\nnumpy NUMPY\n',
    );

    await user.clear(search);
    await user.type(search, 'solving');
    expect(screen.getByRole('status')).toHaveTextContent('1 matching line');
    await user.clear(search);
    await user.type(search, 'scipy');
    expect(screen.getByRole('status')).toHaveTextContent('No matching lines');
    expect(log()?.querySelectorAll('mark')).toHaveLength(0);
    await user.clear(search);
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('notes the start of a log that was not kept', () => {
    render(
      <LogViewer text="the rest\n" skippedBytes={2048} progress="ended" />,
    );
    expect(
      screen.getByText(
        'The first 2 kB of this log aren’t kept: Nebi keeps the last 1 MiB of a job’s output.',
      ),
    ).toBeVisible();
  });

  it('says why a log has no line yet, by where its job is', () => {
    const { rerender } = render(<LogViewer text="" progress="waiting" />);
    expect(log()).toBeNull();
    expect(
      screen.getByText('Waiting to start. The log appears once the job runs.'),
    ).toBeVisible();
    expect(screen.queryByText('Streaming: job in progress')).toBeNull();

    rerender(<LogViewer text="" progress="streaming" />);
    expect(screen.queryByText(/Waiting to start/)).toBeNull();
    expect(screen.queryByText('This job wrote nothing to its log.')).toBeNull();
    expect(screen.getByText('Streaming: job in progress')).toBeVisible();

    rerender(<LogViewer text="" progress="ended" />);
    expect(
      screen.getByText('This job wrote nothing to its log.'),
    ).toBeVisible();
    expect(screen.queryByText('Streaming: job in progress')).toBeNull();
  });

  it('keeps saying it streams under the lines while the job writes', () => {
    render(<LogViewer text={'line\n'} progress="streaming" />);
    expect(log()).toHaveTextContent('line');
    expect(screen.getByText('Streaming: job in progress')).toBeVisible();
  });
});
