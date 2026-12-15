import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { api, refusal } from '@/test/render';
import { job, PROJECT_ID, publication, VERSION_ID, version } from './fixtures';
import { PublishedTo, VersionPublishedBadge } from './Published';
import { PublishResults } from './PublishResults';
import type { Publication } from './plan';
import { renderPiece } from './renderPiece';

function reads(publications: Publication[], versionOver = {}) {
  return [
    http.get(api(`/projects/${PROJECT_ID}/versions`), () =>
      HttpResponse.json({ versions: [{ ...version, ...versionOver }] }),
    ),
    http.get(api(`/projects/${PROJECT_ID}/publications`), () =>
      HttpResponse.json({ publications }),
    ),
  ];
}

const quayFailed = publication({
  id: 'pub-quay',
  registry_id: 'r-quay',
  host: 'quay.io',
  repository: 'nebari/project_1',
  tag: 'b6a9d13',
  status: 'failed',
  error_code: 'denied',
});

const ids = { projectId: PROJECT_ID, versionId: VERSION_ID };

describe('the per-registry results of publishing', () => {
  it('shows nothing while every publication is fine', async () => {
    renderPiece(
      <div data-testid="results">
        <PublishResults {...ids} />
      </div>,
      reads([publication()]),
    );
    await screen.findByRole('banner');
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.getByTestId('results')).toBeEmptyDOMElement();
  });

  it('says which registries a publish failed in, and why, and tries them again', async () => {
    let body: unknown;
    const { user } = renderPiece(<PublishResults {...ids} />, [
      ...reads([publication(), quayFailed]),
      http.post(
        api(`/projects/${PROJECT_ID}/versions/:ref/publish`),
        async ({ request }) => {
          body = await request.json();
          return HttpResponse.json({ job: job() }, { status: 202 });
        },
      ),
      http.get(api('/jobs/job-1'), () => HttpResponse.json(job())),
    ]);
    const banner = await screen.findByRole('alert');
    expect(banner).toHaveTextContent('Couldn’t publish to quay.io');
    expect(banner).toHaveTextContent(
      'quay.io/nebari/project_1:b6a9d13: The registry didn’t allow the push.',
    );
    expect(banner).not.toHaveTextContent('ghcr.io');
    await user.click(within(banner).getByRole('button', { name: 'Try again' }));
    await waitFor(() =>
      expect(body).toEqual({
        targets: [
          {
            registry_id: 'r-quay',
            repository: 'nebari/project_1',
            tag: 'b6a9d13',
          },
        ],
      }),
    );
    expect(
      await screen.findByText('Publishing to quay.io…'),
    ).toBeInTheDocument();
  });

  it('dismisses a failed publish by forgetting it, and shows a refusal', async () => {
    const forgotten: string[] = [];
    let refuse = true;
    const { user } = renderPiece(<PublishResults {...ids} />, [
      ...reads([quayFailed]),
      http.delete(api('/publications/:id'), ({ params }) => {
        if (refuse) return refusal(409, 'project_busy');
        forgotten.push(String(params.id));
        return new HttpResponse(null, { status: 204 });
      }),
    ]);
    const banner = await screen.findByRole('alert');
    await user.click(within(banner).getByRole('button', { name: 'Dismiss' }));
    expect(
      await within(banner).findByText(
        'This project has a job running. Wait for it, or cancel it.',
      ),
    ).toBeInTheDocument();
    refuse = false;
    await user.click(within(banner).getByRole('button', { name: 'Dismiss' }));
    await waitFor(() => expect(forgotten).toEqual(['pub-quay']));
  });

  it('says an unpublish failed, and offers Forget where only forgetting helps', async () => {
    const forgotten: string[] = [];
    const { user } = renderPiece(<PublishResults {...ids} />, [
      ...reads([publication({ error_code: 'unpublish_unsupported' })]),
      http.delete(api('/publications/:id'), ({ params }) => {
        forgotten.push(String(params.id));
        return new HttpResponse(null, { status: 204 });
      }),
    ]);
    const banner = await screen.findByRole('alert');
    expect(banner).toHaveTextContent('Couldn’t unpublish from ghcr.io');
    expect(banner).toHaveTextContent(
      'This registry doesn’t delete published content. Forget it instead.',
    );
    await user.click(within(banner).getByRole('button', { name: 'Forget' }));
    await waitFor(() => expect(forgotten).toEqual(['pub-ghcr']));
  });

  it('has no Forget for an unpublish that can be tried again', async () => {
    renderPiece(<PublishResults {...ids} />, [
      ...reads([publication({ error_code: 'unreachable' })]),
    ]);
    const banner = await screen.findByRole('alert');
    expect(banner).toHaveTextContent('The registry couldn’t be reached.');
    expect(within(banner).queryByRole('button')).toBeNull();
  });

  it('shows a publish that runs', async () => {
    renderPiece(<PublishResults {...ids} />, [
      ...reads([publication({ status: 'publishing' })]),
    ]);
    expect(
      await screen.findByText('Publishing to ghcr.io…'),
    ).toBeInTheDocument();
  });
});

describe('the Published badge and line', () => {
  it('marks a version published here, with its reference', async () => {
    renderPiece(
      <>
        <VersionPublishedBadge {...ids} />
        <PublishedTo {...ids} />
      </>,
      reads([publication()]),
    );
    expect(await screen.findByText('Published')).toBeInTheDocument();
    expect(
      screen.getByText('Published to ghcr.io/example-org/project_1:stable'),
    ).toBeInTheDocument();
  });

  it('names how many registries when there are several, and lists them in a tooltip', async () => {
    const { user } = renderPiece(<PublishedTo {...ids} />, [
      ...reads([publication()], {
        server_publications: [
          {
            host: 'quay.io',
            repository: 'nebari/project_1',
            tag: 'b6a9d13',
            version_id: VERSION_ID,
          },
        ],
      }),
    ]);
    const trigger = await screen.findByText('Published to 2 registries');
    await user.hover(trigger);
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'ghcr.io/example-org/project_1:stable, quay.io/nebari/project_1:b6a9d13',
    );
  });

  it('does not mark a version whose only publish failed', async () => {
    renderPiece(
      <div data-testid="pieces">
        <VersionPublishedBadge {...ids} />
        <PublishedTo {...ids} />
      </div>,
      reads([quayFailed]),
    );
    await screen.findByRole('banner');
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.getByTestId('pieces')).toBeEmptyDOMElement();
  });
});
