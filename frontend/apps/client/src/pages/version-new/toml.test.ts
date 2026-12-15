import { describe, expect, it } from 'vitest';
import {
  describeChanges,
  joinSpec,
  patchManifest,
  platformLabel,
  readManifest,
  splitSpec,
} from './toml';

const manifest = `# A comment that stays
[workspace]
name = "demo"
channels = ["conda-forge"]
platforms = [
  "linux-64",
  "osx-arm64",
]

[dependencies]
python = "3.12.*"
numpy = { version = ">=2.0" }
"odd.name" = "*"

[pypi-dependencies]
requests = ">=2"

[tasks]
start = "python main.py"
`;

describe('readManifest', () => {
  it('reads the platforms, the channels and the dependencies', () => {
    const read = readManifest(manifest);
    expect(read.hasWorkspace).toBe(true);
    expect(read.platforms).toEqual(['linux-64', 'osx-arm64']);
    expect(read.channels).toEqual(['conda-forge']);
    expect(read.dependencies).toEqual([
      { name: 'python', spec: '3.12.*' },
      { name: 'numpy', spec: '>=2.0' },
      { name: 'odd.name', spec: '*' },
    ]);
    expect(read.unsupported).toEqual([]);
  });

  it('reads [project] as the workspace, and flags what the form can’t show', () => {
    const read = readManifest(`[project]
platforms = ["win-64"]
[dependencies]
torch = { version = "2.*", channel = "pytorch" }
local = { path = "./pkg" }
`);
    expect(read.hasWorkspace).toBe(true);
    expect(read.platforms).toEqual(['win-64']);
    expect(read.dependencies).toEqual([]);
    expect(read.unsupported).toEqual(['torch', 'local']);
  });

  it('says when there is no workspace', () => {
    expect(readManifest('[dependencies]\npython = "*"\n').hasWorkspace).toBe(
      false,
    );
  });
});

describe('patchManifest', () => {
  it('writes the platforms and dependencies and keeps every other line', () => {
    const out = patchManifest(manifest, {
      platforms: ['linux-64'],
      dependencies: [
        { name: 'python', spec: '3.12.*' },
        { name: 'scipy', spec: '>=1.11' },
        { name: 'odd.name', spec: '*' },
      ],
    });
    expect(out).toBe(`# A comment that stays
[workspace]
name = "demo"
channels = ["conda-forge"]
platforms = ["linux-64"]

[dependencies]
python = "3.12.*"
scipy = ">=1.11"
"odd.name" = "*"

[pypi-dependencies]
requests = ">=2"

[tasks]
start = "python main.py"
`);
    // What it writes reads back the same.
    expect(readManifest(out).dependencies.map((d) => d.name)).toEqual([
      'python',
      'scipy',
      'odd.name',
    ]);
  });

  it('adds the platforms and a [dependencies] table when there are none', () => {
    const out = patchManifest('[workspace]\nname = "x"\n', {
      platforms: ['win-64'],
      dependencies: [{ name: 'python', spec: '*' }],
    });
    expect(out).toBe(
      '[workspace]\nplatforms = ["win-64"]\nname = "x"\n\n[dependencies]\npython = "*"\n',
    );
  });
});

describe('the version constraint', () => {
  it.each([
    ['>=2.0', ['>=', '2.0']],
    ['3.12.*', ['none', '3.12.*']],
    ['*', ['none', '']],
    ['~=1.4', ['~=', '1.4']],
    ['==1', ['==', '1']],
  ])('splits %s', (spec, parts) => {
    expect(splitSpec(spec)).toEqual(parts);
  });

  it.each([
    ['>=', '2.0', '>=2.0'],
    ['none', '3.12.*', '3.12.*'],
    ['>=', '', '*'],
    ['>=', '<3', '<3'],
  ])('joins %s and %s as %s', (op, version, spec) => {
    expect(joinSpec(op, version)).toBe(spec);
  });
});

describe('describeChanges', () => {
  const before = [
    { name: 'python', spec: '3.12.*' },
    { name: 'numpy', spec: '>=2.0' },
    { name: 'rich', spec: '*' },
  ];
  it('says what was added, removed and changed', () => {
    expect(
      describeChanges(before, [
        { name: 'python', spec: '3.13.*' },
        { name: 'numpy', spec: '>=2.0' },
        { name: 'scipy', spec: '*' },
        { name: 'pandas', spec: '*' },
        { name: 'polars', spec: '*' },
      ]),
    ).toBe('Added scipy, pandas and polars, removed rich, changed python');
  });

  it('suggests nothing when nothing changed', () => {
    expect(describeChanges(before, before)).toBeNull();
  });
});

it('names the common platforms', () => {
  expect(platformLabel('linux-64')).toBe('linux-64 · Linux');
  expect(platformLabel('linux-ppc64le')).toBe('linux-ppc64le');
});
