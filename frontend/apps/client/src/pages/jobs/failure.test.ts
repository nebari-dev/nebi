import { describe, expect, it } from 'vitest';
import { failureDetails } from './failure';

const A = '4a2e9f1c0000000000000000000000000000000000000000000000000000000a';
const B = '91d4a2c00000000000000000000000000000000000000000000000000000000b';

describe('a failed job’s error_details in words', () => {
  it('lists the versions this machine is missing (not_latest)', () => {
    expect(
      failureDetails({
        error_code: 'not_latest',
        error_details: {
          host: 'nebi.example.org',
          missing: [{ id: A, description: 'Added seaborn', pushed_by: 'bob' }],
          missing_count: 3,
        },
      }),
    ).toEqual([
      'nebi.example.org has 3 versions this machine doesn’t have:',
      '“Added seaborn” (4a2e9f1), pushed by bob',
    ]);
  });

  it('counts both sides of a split (diverged)', () => {
    expect(
      failureDetails({
        error_code: 'diverged',
        error_details: {
          host: 'nebi.example.org',
          unpushed: 1,
          missing: [],
          missing_count: 2,
        },
      }),
    ).toEqual([
      '1 version here isn’t on the server.',
      'nebi.example.org has 2 versions this machine doesn’t have.',
    ]);
  });

  it('says where each tag is (tag_conflict)', () => {
    expect(
      failureDetails({
        error_code: 'tag_conflict',
        error_details: {
          tags: [
            {
              name: 'prod',
              state: 'conflict',
              version_id: A,
              server_version_id: B,
            },
          ],
        },
      }),
    ).toEqual(['prod: here on (4a2e9f1), on the server on (91d4a2c)']);
  });

  it('says why a version was refused (version_rejected)', () => {
    expect(
      failureDetails({
        error_code: 'version_rejected',
        error_details: {
          version_id: A,
          reason: 'id_mismatch',
          host: 'nebi.example.org',
        },
      }),
    ).toEqual([
      'Version (4a2e9f1)',
      'Its ID doesn’t match its files.',
      'Refused by nebi.example.org.',
    ]);
  });

  it('lists the publications that keep a version (version_published)', () => {
    expect(
      failureDetails({
        error_code: 'version_published',
        error_details: {
          version_id: A,
          publications: [{ host: 'ghcr.io', repository: 'acme/ds', tag: 'v1' }],
        },
      }),
    ).toEqual(['Published at ghcr.io/acme/ds:v1']);
  });

  it('names the changed files (working_copy_modified)', () => {
    expect(
      failureDetails({
        error_code: 'working_copy_modified',
        error_details: { files: ['pixi.toml', 'pixi.lock'] },
      }),
    ).toEqual(['Changed: pixi.toml, pixi.lock']);
  });

  it('has nothing to add for a code without details', () => {
    expect(failureDetails({ error_code: 'server_denied' })).toEqual([]);
    expect(failureDetails({})).toEqual([]);
  });
});
