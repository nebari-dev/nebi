# pixi.lock fixtures

Real lock files, not edited, for the tests of ReadLock (lock.go). Each
directory holds the pixi.toml that was locked and the pixi.lock that pixi
wrote for it. They were written on 2026-12-11 by running `pixi lock` in a
scratch directory with PIXI_HOME and PIXI_CACHE_DIR pointed at scratch
directories, on macOS arm64, against conda-forge and PyPI as they were that
day. The workspaces with a PyPI path dependency also had a small `localpkg`
Python project (a pyproject.toml with hatchling as build backend), which is
not kept here: the lock file is all the tests read.

| Directory | Written by | Lock `version:` | What it covers |
|---|---|---|---|
| `v7-pixi-0.82.1` | pixi 0.82.1, the minimum version nebi accepts (`MinimumVersion` in `internal/pixi/version.go`) | 7 | one environment, two platforms, a conda dependency written as a table with a channel, a PyPI package from the index, one from git and one from a local path |
| `v7-pixi-0.86.0-two-envs` | pixi 0.86.0, the latest release on that day | 7 | two environments (`default` and `test`), two platforms, conda packages and a PyPI package from the index |
| `v6-pixi-0.67.2-two-envs` | pixi 0.67.2, a release from before lock format 7 | 6 | two environments, two platforms, conda packages and PyPI packages from the index, git and a local path |

Formats 6 and 7 differ in ways ReadLock handles: format 7 has a top-level
`platforms` list and keys each environment's packages by platform name,
format 6 keys them by subdir; format 7 can record a PyPI package's index and
leaves out the version of a PyPI package built from a local path, format 6
records the version. Conda packages record no name, version or build when
the file name of their URL gives them, and record their download size in
`size`. PyPI packages record no size in either format.
