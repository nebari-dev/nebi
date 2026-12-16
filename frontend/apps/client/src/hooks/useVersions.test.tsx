import { renderHook, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { server } from '@/test/msw';
import { api, testQueryClient, withQueryClient } from '@/test/render';
import { useVersionSpec, versionKeys } from './useVersions';

describe('what is read from a version\u2019s files', () => {
  it('is not read again when the project\u2019s keys are invalidated', async () => {
    let reads = 0;
    server.use(
      http.get(api('/projects/p-1/versions/v-1/spec'), () => {
        reads += 1;
        // The second read is of a version that is gone: a rebase moved it.
        return reads === 1
          ? HttpResponse.json({ version_id: 'v-1', dependencies: [] })
          : HttpResponse.json(
              { error: { code: 'not_found', message: 'gone' } },
              { status: 404 },
            );
      }),
    );
    const queryClient = testQueryClient();
    const { result } = renderHook(() => useVersionSpec('p-1', 'v-1'), {
      wrapper: withQueryClient(queryClient),
    });
    await waitFor(() => expect(result.current.data?.version_id).toBe('v-1'));

    await queryClient.invalidateQueries({
      queryKey: versionKeys.project('p-1'),
    });
    await queryClient.invalidateQueries({ queryKey: versionKeys.all });

    expect(reads).toBe(1);
    expect(result.current.data?.version_id).toBe('v-1');
    expect(result.current.isError).toBe(false);
  });

  it('is read again while it has no answer', async () => {
    let reads = 0;
    server.use(
      http.get(api('/projects/p-1/versions/v-2/spec'), () => {
        reads += 1;
        return reads === 1
          ? HttpResponse.json(
              { error: { code: 'not_found', message: 'not here yet' } },
              { status: 404 },
            )
          : HttpResponse.json({ version_id: 'v-2', dependencies: [] });
      }),
    );
    const queryClient = testQueryClient();
    const { result } = renderHook(() => useVersionSpec('p-1', 'v-2'), {
      wrapper: withQueryClient(queryClient),
    });
    await waitFor(() => expect(result.current.isError).toBe(true));

    await queryClient.invalidateQueries({
      queryKey: versionKeys.project('p-1'),
    });

    await waitFor(() => expect(result.current.data?.version_id).toBe('v-2'));
    expect(reads).toBe(2);
  });
});
