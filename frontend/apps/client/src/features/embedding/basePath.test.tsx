// The app under a base path (https://github.com/nebari-dev/nebi/issues/746,
// part 2): nebi-web started with --base-path /nebi injects it as
// window.__NEBI_BASE_PATH__, and the router, every API call, the log
// stream and the downloads stay under it. The end-to-end proof against a
// real nebi-web is e2e-client/embedding.spec.ts.
import { ThemeProvider } from '@nebi/ui/hooks/theme-provider';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import App from '@/App';
import { jobsApi } from '@/api/jobs';
import { versionsApi } from '@/api/versions';
import { THEME_KEY } from '@/lib/preferences';
import { jobLogUrl } from '@/pages/jobs/hooks';
import { server } from '@/test/msw';
import { defaultHandlers, testQueryClient } from '@/test/render';

const requested: string[] = [];
const record = ({ request }: { request: Request }) => {
  requested.push(new URL(request.url).pathname);
};

beforeEach(() => {
  requested.length = 0;
  server.events.on('request:start', record);
  window.__NEBI_BASE_PATH__ = '/nebi';
});
afterEach(() => {
  server.events.removeListener('request:start', record);
});

describe('under a base path', () => {
  it('opens a route by its URL under the base path, links under it, and calls the API under it', async () => {
    window.history.replaceState(null, '', '/nebi/projects');
    server.use(...defaultHandlers);
    const user = userEvent.setup();
    render(
      <ThemeProvider storageKey={THEME_KEY}>
        <App queryClient={testQueryClient()} />
      </ThemeProvider>,
    );
    await screen.findByRole('heading', { level: 1, name: 'Projects' });
    const bar = screen.getByRole('banner');
    expect(
      within(bar).getByRole('link', { name: 'Nebi home' }),
    ).toHaveAttribute('href', '/nebi/projects');
    expect(within(bar).getByRole('link', { name: 'Jobs' })).toHaveAttribute(
      'href',
      '/nebi/jobs',
    );
    await user.click(within(bar).getByRole('link', { name: 'Server' }));
    await waitFor(() => expect(window.location.pathname).toBe('/nebi/server'));

    expect(requested.length).toBeGreaterThan(0);
    for (const path of requested) expect(path).toMatch(/^\/nebi\/api\/v1\//);
  });

  it('the root of the base path opens the projects list', async () => {
    window.history.replaceState(null, '', '/nebi/');
    server.use(...defaultHandlers);
    render(
      <ThemeProvider storageKey={THEME_KEY}>
        <App queryClient={testQueryClient()} />
      </ThemeProvider>,
    );
    await screen.findByRole('heading', { level: 1, name: 'Projects' });
    expect(window.location.pathname).toBe('/nebi/projects');
  });

  it('the log stream and the downloads are under the base path', () => {
    const origin = window.location.origin;
    expect(jobsApi.logStreamUrl('j-1')).toBe(
      `${origin}/nebi/api/v1/jobs/j-1/logs/stream`,
    );
    expect(jobLogUrl('j-1')).toBe(`${origin}/nebi/api/v1/jobs/j-1/logs`);
    expect(versionsApi.archiveUrl('p-1', 'v-1')).toBe(
      `${origin}/nebi/api/v1/projects/p-1/versions/v-1/archive`,
    );
  });
});
