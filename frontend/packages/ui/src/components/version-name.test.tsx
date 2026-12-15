import { VersionName } from '@nebi/ui/components/version-name';
import { shortId, versionIdName, versionName } from '@nebi/ui/lib/version-name';
import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';

const version = {
  description: 'Added seaborn',
  id: '4a2e9f1c0b7d5e3a9f8c6b4d2e0f1a3c5b7d9e1f2a4c6e8b0d2f4a6c8e0b2d4f',
};

describe('versionName', () => {
  it('is the description in typographic quotes and the short ID in brackets', () => {
    expect(versionName(version)).toBe('“Added seaborn” (4a2e9f1)');
  });

  it('trims the description and keeps 7 characters of the ID', () => {
    expect(
      versionName({ description: '  Bumped pandas  ', id: 'a91c04e99' }),
    ).toBe('“Bumped pandas” (a91c04e)');
    expect(shortId('3e7f0c8aa')).toBe('3e7f0c8');
  });

  it('names a version known only by its ID by the short ID in brackets', () => {
    expect(versionIdName('4a2e9f1c0b7d')).toBe('(4a2e9f1)');
    expect(versionName({ id: '4a2e9f1c0b7d' })).toBe('(4a2e9f1)');
    expect(versionName({ id: '4a2e9f1c0b7d', description: '  ' })).toBe(
      '(4a2e9f1)',
    );
    expect(versionName({ id: '4a2e9f1c0b7d', description: null })).toBe(
      '(4a2e9f1)',
    );
  });
});

describe('VersionName', () => {
  it('shows the same characters in semibold', () => {
    render(<VersionName version={version} />);
    const name = screen.getByText('“Added seaborn” (4a2e9f1)');
    expect(name).toHaveClass('font-semibold');
  });

  it('shortens the description inside the quotes and always keeps the ID', () => {
    const { container } = render(
      <VersionName
        truncate
        version={{ description: 'Added the pytorch channel', id: '3e7f0c8aa' }}
      />,
    );
    const root = container.querySelector('[data-slot="version-name"]');
    expect(root).toHaveTextContent('“Added the pytorch channel” (3e7f0c8)');
    expect(root).toHaveAttribute(
      'title',
      '“Added the pytorch channel” (3e7f0c8)',
    );
    const [description, id] = Array.from(root?.children ?? []);
    expect(description).toHaveClass('truncate');
    expect(description).toHaveTextContent('“Added the pytorch channel');
    expect(id).toHaveClass('shrink-0');
    expect(id).toHaveTextContent('” (3e7f0c8)');
  });

  it('shows the short ID alone for a version without a description', () => {
    const { container } = render(
      <VersionName truncate version={{ description: ' ', id: '3e7f0c8aa' }} />,
    );
    const root = container.querySelector('[data-slot="version-name"]');
    expect(root).toHaveTextContent(/^\(3e7f0c8\)$/);
    expect(root).toHaveClass('font-semibold');
  });
});
