import { describe, expect, it } from 'vitest';
import { makeDummyToken, parseGroups, usernameProblem } from './dummy';

function decode(part: string): unknown {
  const binary = atob(part.replace(/-/g, '+').replace(/_/g, '/'));
  const bytes = Uint8Array.from(binary, (c) => c.charCodeAt(0));
  return JSON.parse(new TextDecoder().decode(bytes));
}

describe('makeDummyToken', () => {
  it('makes the unsigned token the dummy server reads', () => {
    const token = makeDummyToken('zoë', ['admin', 'data']);
    const [header, claims, signature] = token.split('.');
    expect(decode(header)).toEqual({ alg: 'none', typ: 'JWT' });
    expect(decode(claims)).toEqual({ user: 'zoë', groups: ['admin', 'data'] });
    expect(signature).toBe('');
    expect(token).not.toMatch(/[+/=]/);
  });

  it('leaves out groups when there are none', () => {
    expect(decode(makeDummyToken('a', []).split('.')[1])).toEqual({
      user: 'a',
    });
  });
});

describe('parseGroups', () => {
  it('trims, drops empty names and repeats', () => {
    expect(parseGroups(' admin, ,data,admin ')).toEqual(['admin', 'data']);
    expect(parseGroups('')).toEqual([]);
  });
});

describe('usernameProblem', () => {
  it('asks for a name no longer than the server takes', () => {
    expect(usernameProblem('  ')).toBe('Enter a username.');
    expect(usernameProblem('a'.repeat(255))).toBeNull();
    expect(usernameProblem('é'.repeat(128))).toBe('This username is too long.');
  });
});
