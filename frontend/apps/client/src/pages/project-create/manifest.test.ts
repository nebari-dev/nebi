import { describe, expect, it } from 'vitest';
import {
  joinConstraint,
  manifestFor,
  missingVersionError,
  packageSpec,
  packagesMissingVersion,
  platformLabel,
  readManifest,
  splitConstraint,
  tagProblem,
  tomlSyntaxError,
  versionMissing,
  withManifestName,
  writtenConstraint,
} from './manifest';

describe('platforms', () => {
  it('names a platform as the picker does', () => {
    expect(platformLabel('osx-arm64', 'osx-arm64')).toBe(
      'osx-arm64 · this machine',
    );
    expect(platformLabel('linux-64', 'osx-arm64')).toBe('linux-64 · Linux');
    expect(platformLabel('linux-ppc64le', 'osx-arm64')).toBe('linux-ppc64le');
  });
});

describe('version constraints', () => {
  it('joins an operator and a version', () => {
    expect(joinConstraint('>=', '3.11')).toBe('>=3.11');
    expect(joinConstraint('>=', ' ')).toBe('>=');
    expect(joinConstraint('none', ' ')).toBe('*');
    expect(joinConstraint('none', '1.2.*')).toBe('1.2.*');
    expect(joinConstraint('>=', '<2')).toBe('<2');
  });

  it('splits a constraint for the picker', () => {
    expect(splitConstraint('>=3.11')).toEqual(['>=', '3.11']);
    expect(splitConstraint('~=1.4')).toEqual(['~=', '1.4']);
    expect(splitConstraint('>1')).toEqual(['>', '1']);
    expect(splitConstraint('1.2.*')).toEqual(['none', '1.2.*']);
    expect(splitConstraint('*')).toEqual(['none', '']);
    expect(splitConstraint('<=')).toEqual(['<=', '']);
  });

  // The cases of the new-version form's own copy, which this replaced.
  it.each([
    ['>=2.0', ['>=', '2.0']],
    ['3.12.*', ['none', '3.12.*']],
    ['*', ['none', '']],
    ['~=1.4', ['~=', '1.4']],
    ['==1', ['==', '1']],
  ])('splits %s', (spec, parts) => {
    expect(splitConstraint(spec)).toEqual(parts);
  });

  it.each([
    ['>=', '2.0', '>=2.0'],
    ['none', '3.12.*', '3.12.*'],
    ['>=', '', '>='],
    ['none', '', '*'],
    ['>=', '<3', '<3'],
  ])('joins %s and %s as %s', (op, version, spec) => {
    expect(joinConstraint(op, version)).toBe(spec);
  });

  it('sends a row as the API’s PackageSpec', () => {
    expect(packageSpec({ name: 'python', constraint: '>=3.11' })).toEqual({
      name: 'python',
      operator: '>=',
      constraint: '3.11',
    });
    expect(packageSpec({ name: 'numpy', constraint: '1.2.*' })).toEqual({
      name: 'numpy',
      constraint: '1.2.*',
    });
    expect(packageSpec({ name: 'pandas', constraint: '*' })).toEqual({
      name: 'pandas',
    });
  });

  it('knows an operator with no version', () => {
    for (const constraint of ['>=', '==', '<', ' ~= ']) {
      expect(versionMissing(constraint)).toBe(true);
    }
    for (const constraint of ['', '*', '>=1', '1.2.*', '=1.2']) {
      expect(versionMissing(constraint)).toBe(false);
    }
    expect(
      packagesMissingVersion([
        { name: 'python', constraint: '>=3.11' },
        { name: 'numpy', constraint: '==' },
        { name: 'pandas', constraint: '*' },
        { name: 'scipy', constraint: '<' },
      ]),
    ).toEqual(['numpy', 'scipy']);
  });

  it('says which packages need a version', () => {
    expect(missingVersionError([])).toBeNull();
    expect(missingVersionError(['numpy'])).toBe(
      'Enter a version for numpy, or set its operator to None to allow any version.',
    );
    expect(missingVersionError(['numpy', 'scipy'])).toBe(
      'Enter a version for numpy and scipy, or set their operator to None to allow any version.',
    );
    expect(missingVersionError(['a', 'b', 'c'])).toBe(
      'Enter a version for a, b and c, or set their operator to None to allow any version.',
    );
  });

  it('writes an operator with no version to pixi.toml as any version', () => {
    expect(writtenConstraint('>=')).toBe('*');
    expect(writtenConstraint('')).toBe('*');
    expect(writtenConstraint('>=1')).toBe('>=1');
    expect(
      manifestFor('demo', {
        channels: ['conda-forge'],
        platforms: ['linux-64'],
        packages: [{ name: 'numpy', constraint: '==' }],
      }),
    ).toContain('numpy = "*"');
  });
});

describe('tags', () => {
  it('takes what the API takes', () => {
    expect(tagProblem('stable')).toBeNull();
    expect(tagProblem('v1.2_rc-1')).toBeNull();
    expect(tagProblem('2026')).toBeNull();
    expect(tagProblem('_x')).toBeNull();
  });

  it('says why a tag is refused', () => {
    expect(tagProblem('has space')).toBe(
      '“has space” can’t be used: tags use letters, numbers, dots, hyphens and underscores.',
    );
    expect(tagProblem('-x')).toMatch(/must start with/);
    expect(tagProblem('a'.repeat(129))).toMatch(/at most 128/);
    expect(tagProblem('Latest')).toMatch(/latest always names/);
    expect(tagProblem('sha-abc')).toMatch(/sha-/);
    expect(tagProblem('a'.repeat(64))).toMatch(/version ID/);
  });
});

describe('pixi.toml', () => {
  const draft = {
    channels: ['conda-forge'],
    platforms: ['linux-64', 'osx-arm64'],
    packages: [
      { name: 'python', constraint: '>=3.11' },
      { name: 'ruamel.yaml', constraint: '*' },
    ],
  };

  it('is written from the form', () => {
    expect(manifestFor('demo', draft)).toBe(`[workspace]
name = "demo"
channels = ["conda-forge"]
platforms = ["linux-64", "osx-arm64"]

[dependencies]
python = ">=3.11"
"ruamel.yaml" = "*"
`);
  });

  it('reads back what it wrote, losing nothing', () => {
    const read = readManifest(manifestFor('demo', draft));
    expect(read).toEqual({
      name: 'demo',
      draft,
      hasWorkspace: true,
      dropped: [],
    });
  });

  it('gets a new name in its [workspace] or [project] table', () => {
    expect(withManifestName(manifestFor('a', draft), 'b')).toContain(
      'name = "b"',
    );
    expect(
      withManifestName(
        '[project]\nname = "a"\n[dependencies]\nname = "x"\n',
        'b',
      ),
    ).toBe('[project]\nname = "b"\n[dependencies]\nname = "x"\n');
  });

  it('reads multi-line arrays, comments and [project]', () => {
    const read = readManifest(`# a comment
[project]
name = "legacy" # the name
channels = [
  "conda-forge", # main
  "bioconda",
]
platforms = ['linux-64']

[dependencies]
python = "3.12.*"
"scikit-learn" = ""
`);
    expect(read.hasWorkspace).toBe(true);
    expect(read.name).toBe('legacy');
    expect(read.draft).toEqual({
      channels: ['conda-forge', 'bioconda'],
      platforms: ['linux-64'],
      packages: [
        { name: 'python', constraint: '3.12.*' },
        { name: 'scikit-learn', constraint: '*' },
      ],
    });
    expect(read.dropped).toEqual([]);
  });

  it('lists what the form cannot show', () => {
    const read = readManifest(`[workspace]
name = "demo"
version = "0.1.0"
channels = ["conda-forge"]
platforms = ["linux-64"]

[dependencies]
numpy = { version = ">=2", channel = "bioconda" }
scipy = { version = ">=1" }
torch.version = ">=2"

[pypi-dependencies]
requests = "*"

[tasks]
start = "python main.py"

[[feature.gpu.system-requirements]]
cuda = "12"
`);
    expect(read.draft.packages).toEqual([
      { name: 'numpy', constraint: '>=2' },
      { name: 'scipy', constraint: '>=1' },
    ]);
    expect(read.dropped).toEqual([
      '[workspace] version',
      '[dependencies] numpy',
      '[dependencies] torch',
      '[pypi-dependencies]',
      '[tasks]',
      '[[feature.gpu.system-requirements]]',
    ]);
  });

  it('knows a pixi.toml with no [workspace]', () => {
    const read = readManifest('[dependencies]\npython = "*"\n');
    expect(read.hasWorkspace).toBe(false);
    expect(read.draft.platforms).toEqual([]);
  });
});

describe('tomlSyntaxError', () => {
  it('takes a pixi.toml the forms write', () => {
    expect(
      tomlSyntaxError(
        manifestFor('demo', {
          channels: ['conda-forge'],
          platforms: ['linux-64', 'osx-arm64'],
          packages: [{ name: 'python', constraint: '>=3.11' }],
        }),
      ),
    ).toBeNull();
    expect(
      tomlSyntaxError(
        '# a comment\n[workspace]\nplatforms = [\n  "linux-64", # here\n  "osx-arm64",\n]\n[dependencies]\n"odd.name" = { version = ">=1" }\n[[tool.x]]\n',
      ),
    ).toBeNull();
    expect(
      tomlSyntaxError(
        '[tasks]\nlong = """\necho \'one\necho "two\n"""\nshort = \'\'\'x\'\'\'\n',
      ),
    ).toBeNull();
  });

  it('says where the syntax error is', () => {
    expect(tomlSyntaxError('[workspace]\nplatforms = ["linux-64"')).toBe(
      'pixi.toml has a syntax error on line 2: a “[” or “{” is never closed.',
    );
    expect(tomlSyntaxError('[workspace\nname = "x"')).toBe(
      'pixi.toml has a syntax error on line 1: a table name isn’t closed with “]”.',
    );
    expect(tomlSyntaxError('[workspace]\nname = "x\n')).toBe(
      'pixi.toml has a syntax error on line 2: a string isn’t closed.',
    );
    expect(tomlSyntaxError('[workspace]\njust words\n')).toBe(
      'pixi.toml has a syntax error on line 2: it isn’t a [table] or a key = value.',
    );
    expect(tomlSyntaxError('[workspace]\nplatforms = ]\n')).toBe(
      'pixi.toml has a syntax error on line 2: a bracket is closed that wasn’t opened.',
    );
  });
});
