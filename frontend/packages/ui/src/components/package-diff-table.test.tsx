import { PackageDiffTable } from '@nebi/ui/components/package-diff-table';
import type { DiffRow } from '@nebi/ui/lib/package-diff';
import { render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';

/** The dash of the side without the package (U+2014, built so no source line holds one). */
const DASH = String.fromCodePoint(0x2014);

const rows: DiffRow[] = [
  {
    key: 'conda:numpy',
    change: 'added',
    base: null,
    to: { line: 2, name: 'numpy', kind: 'conda', detail: '>=2.0 · 2.1.3' },
  },
  {
    key: 'conda:python',
    change: 'changed',
    base: { line: 1, name: 'python', kind: 'conda', detail: '3.11.*' },
    to: { line: 1, name: 'python', kind: 'conda', detail: '3.12.*' },
  },
  {
    key: 'pypi:rich',
    change: 'removed',
    base: { line: 2, name: 'rich', kind: 'pypi', detail: '13.9.4' },
    to: null,
  },
  {
    key: 'conda:pip',
    change: 'same',
    base: { line: 3, name: 'pip', kind: 'conda', detail: '24.3' },
    to: { line: 3, name: 'pip', kind: 'conda', detail: '24.3' },
  },
];

function table(props: Partial<Parameters<typeof PackageDiffTable>[0]> = {}) {
  render(
    <PackageDiffTable
      label="Requested packages"
      baseTitle="“First version” (4a2e9f1)"
      toTitle="“Added numpy” (91d4a2c)"
      rows={rows}
      {...props}
    />,
  );
  return screen.getByRole('table', { name: 'Requested packages' });
}

/** The cells of a body row as their text, the hidden gap between the sides included. */
function cells(row: HTMLElement) {
  return Array.from(row.querySelectorAll('td'), (cell) => cell.textContent);
}

describe('PackageDiffTable', () => {
  it('heads each side with its version', () => {
    const t = table();
    const head = within(t).getAllByRole('columnheader');
    expect(head.map((h) => h.textContent)).toEqual([
      '“First version” (4a2e9f1)',
      '“Added numpy” (91d4a2c)',
    ]);
    expect(t.querySelectorAll('th')[1]).toHaveAttribute('aria-hidden', 'true');
  });

  it('draws each package with a line number, a marker and its version, and a dash on the side without it', () => {
    const t = table();
    const body = within(t).getAllByRole('row').slice(1);
    expect(cells(body[0])).toEqual([
      '',
      '',
      DASH,
      '',
      '2',
      '+',
      'numpy>=2.0 · 2.1.3',
    ]);
    expect(cells(body[1])).toEqual([
      '1',
      '~',
      'python3.11.*',
      '',
      '1',
      '~',
      'python3.12.*',
    ]);
    expect(cells(body[2])).toEqual([
      '2',
      '−',
      'rich (pypi)13.9.4',
      '',
      '',
      '',
      DASH,
    ]);
    expect(cells(body[3])).toEqual([
      '3',
      '',
      'pip24.3',
      '',
      '3',
      '',
      'pip24.3',
    ]);
  });

  it('names each change marker and tints the side by the change', () => {
    const t = table();
    const [added, changed, removed] = within(t).getAllByRole('row').slice(1);
    const marker = within(added).getByRole('cell', { name: 'added' });
    expect(marker).toHaveClass('bg-success', 'text-success-foreground');
    expect(
      within(changed).getAllByRole('cell', { name: 'changed' }),
    ).toHaveLength(2);
    expect(within(removed).getByRole('cell', { name: 'removed' })).toHaveClass(
      'bg-destructive',
      'text-destructive-foreground',
    );
  });

  it('marks a build-only change and drops line numbers when asked', () => {
    const t = table({
      lines: false,
      rows: [
        {
          key: 'conda:numpy',
          change: 'changed',
          buildOnly: true,
          base: {
            name: 'numpy',
            kind: 'conda',
            detail: '2.1.3 py312_0',
            size: 8_000_000,
          },
          to: {
            name: 'numpy',
            kind: 'conda',
            detail: '2.1.3 py312_1',
            size: null,
          },
        },
      ],
    });
    const row = within(t).getAllByRole('row')[1];
    expect(cells(row)).toEqual([
      '~',
      'numpy2.1.3 py312_0 · 8\u00a0MB',
      '',
      '~',
      'numpy2.1.3 py312_1 · size unknown',
    ]);
    expect(
      within(row).getAllByRole('cell', { name: 'changed, build only' }),
    ).toHaveLength(2);
    expect(
      within(row).getByTitle('pixi.lock doesn’t record this package’s size'),
    ).toHaveTextContent('size unknown');
  });

  it('says what its empty text says when there is no row', () => {
    const t = table({ rows: [], empty: 'Neither version requests a package.' });
    const body = within(t).getAllByRole('row').slice(1);
    expect(body).toHaveLength(1);
    expect(body[0]).toHaveTextContent('Neither version requests a package.');
  });

  it('shows nothing under its head with no row and no empty text', () => {
    const t = table({ rows: [] });
    expect(within(t).getAllByRole('row')).toHaveLength(1);
  });
});
