import { describe, expect, it } from 'vitest';
import { describeChanges, patchManifest, readManifest } from './toml';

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
      { name: 'python', constraint: '3.12.*' },
      { name: 'numpy', constraint: '>=2.0' },
      { name: 'odd.name', constraint: '*' },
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

  it('flags a dotted dependency key once, and reads a quoted one as a name', () => {
    const read = readManifest(`[workspace]
platforms = ["linux-64"]
[dependencies]
numpy.version = ">=1"
numpy.channel = "conda-forge"
scipy . version = "*"
"odd.name" = "*"
python = "3.12.*"
`);
    expect(read.dependencies).toEqual([
      { name: 'odd.name', constraint: '*' },
      { name: 'python', constraint: '3.12.*' },
    ]);
    expect(read.unsupported).toEqual(['numpy', 'scipy']);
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
        { name: 'python', constraint: '3.12.*' },
        { name: 'scipy', constraint: '>=1.11' },
        { name: 'odd.name', constraint: '*' },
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
      dependencies: [{ name: 'python', constraint: '*' }],
    });
    expect(out).toBe(
      '[workspace]\nplatforms = ["win-64"]\nname = "x"\n\n[dependencies]\npython = "*"\n',
    );
  });
});

describe('describeChanges', () => {
  const before = [
    { name: 'python', constraint: '3.12.*' },
    { name: 'numpy', constraint: '>=2.0' },
    { name: 'rich', constraint: '*' },
  ];
  it('says what was added, removed and changed', () => {
    expect(
      describeChanges(before, [
        { name: 'python', constraint: '3.13.*' },
        { name: 'numpy', constraint: '>=2.0' },
        { name: 'scipy', constraint: '*' },
        { name: 'pandas', constraint: '*' },
        { name: 'polars', constraint: '*' },
      ]),
    ).toBe('Added scipy, pandas and polars, removed rich, changed python');
  });

  it('suggests nothing when nothing changed', () => {
    expect(describeChanges(before, before)).toBeNull();
  });
});
