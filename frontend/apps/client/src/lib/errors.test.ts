import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { ApiError } from '@/api/errors';
import {
  ERROR_TEXT,
  errorText,
  fieldError,
  JOB_FAILED_TEXT,
  jobErrorText,
} from './errors';

const repo = path.resolve(__dirname, '../../../../..');

/** The codes a Go source directory declares: Code… = "…". */
function goCodes(dir: string): string[] {
  const codes = new Set<string>();
  for (const file of readdirSync(path.join(repo, dir))) {
    if (!file.endsWith('.go') || file.endsWith('_test.go')) continue;
    const source = readFileSync(path.join(repo, dir, file), 'utf8');
    for (const match of source.matchAll(/\bCode[A-Za-z]+\s*=\s*"([a-z_]+)"/g)) {
      codes.add(match[1]);
    }
  }
  return [...codes].sort();
}

describe('ERROR_TEXT', () => {
  const apiCodes = goCodes('internal/client/api');
  const publicationCodes = goCodes('internal/client/sdk/registry');

  it('reads the codes of the Go source', () => {
    // A guard on the reading itself: the API has dozens of codes.
    expect(apiCodes.length).toBeGreaterThan(80);
    expect(apiCodes).toContain('name_taken');
    expect(publicationCodes).toContain('auth_failed');
  });

  it('has text for every code the client API answers', () => {
    expect(apiCodes.filter((code) => !ERROR_TEXT[code])).toEqual([]);
  });

  it('has text for every code a publication carries', () => {
    expect(publicationCodes.filter((code) => !ERROR_TEXT[code])).toEqual([]);
  });

  it('never shows a bare status code', () => {
    for (const text of Object.values(ERROR_TEXT)) {
      expect(text).not.toMatch(/\b[45]\d\d\b/);
    }
  });
});

describe('errorText', () => {
  it('maps a code to its text, else falls back to the API message', () => {
    expect(errorText(new ApiError(409, 'name_taken', 'name x is taken'))).toBe(
      'A project with that name already exists.',
    );
    expect(
      errorText(new ApiError(409, 'brand_new_code', 'something new')),
    ).toBe('something new');
    expect(errorText(new ApiError(0, 'network_error', ''))).toMatch(
      /isn’t answering/,
    );
  });
});

describe('fieldError', () => {
  it('puts a field refusal under its field only', () => {
    const taken = new ApiError(409, 'name_taken', 'taken');
    expect(fieldError(taken, 'name')).toBe(
      'A project with that name already exists.',
    );
    expect(fieldError(taken, 'path')).toBeUndefined();
    expect(fieldError(new ApiError(409, 'path_taken', 'x'), 'path')).toBe(
      'That folder holds another project, or is inside one.',
    );
    expect(
      fieldError(new ApiError(409, 'server_name_taken', 'x'), 'server_name'),
    ).toBe('A project with that name already exists on the server.');
    expect(
      fieldError(new ApiError(409, 'server_auth_failed', 'x'), 'token'),
    ).toBe('This token isn’t valid or has expired. Paste a new one.');
  });

  it('reads the field of invalid_request from details.field, with the API’s message', () => {
    const error = new ApiError(
      400,
      'invalid_request',
      'description is required',
      {
        field: 'description',
      },
    );
    expect(fieldError(error, 'description')).toBe('description is required');
    expect(fieldError(error, 'name')).toBeUndefined();
  });

  it('is undefined for an error that is no field’s', () => {
    expect(fieldError(new ApiError(500, 'internal_error', 'x'), 'name')).toBe(
      undefined,
    );
    expect(fieldError(new Error('x'), 'name')).toBeUndefined();
  });
});

describe('jobErrorText', () => {
  it('reads a failed job’s error_code, else says to see the log, never the raw message', () => {
    const failed = { error_code: 'diverged', error: 'pull: diverged' };
    expect(jobErrorText(failed)).toBe(
      'This project and the server have different new versions.',
    );
    // c63-job-details-failed: the prototype's sentence, as the job's own
    // message is the backend's words.
    const raw = { error_code: undefined, error: 'pixi install failed: exit 1' };
    expect(jobErrorText(raw)).toBe(
      'This job couldn’t be completed successfully. Please see logs for details.',
    );
    const unknown = { error_code: 'no_such_code', error: 'boom' };
    expect(jobErrorText(unknown)).toBe(JOB_FAILED_TEXT);
  });
});
