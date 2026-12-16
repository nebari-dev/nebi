# Comparison fixture

Two versions of one project, `base` and `to`, for the tests of Compare
(compare.go). Unlike `testdata/locks`, these files are written by hand: pixi
does not lock a conda package and a PyPI package of the same name side by
side, and the tests need both. The locks have the layout of lock format 7.

What `to` changes, per environment and platform:

| Environment and platform | Change |
|---|---|
| `default` on `linux-64` | conda `numpy` new version; PyPI `numpy` unchanged; `openssl` new build only; `python` and `zlib` unchanged; `newpkg` and PyPI `flask` added; `oldpkg` and PyPI `requests` removed; PyPI `six` removed and conda `six` added (same name, two packages) |
| `default` on `osx-arm64` | only in `base`: removed |
| `default` on `win-64` | only in `to`: added |
| `test` on `linux-64` | only in `base`: the environment is removed |
| `docs` on `linux-64` | only in `to`: the environment is added |
