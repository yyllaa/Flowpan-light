# Flowpan First-Party Plugin Market

This directory is the first-party Flowpan plugin market source. Flowpan reads
`index.json` when a user adds this repository as a plugin source.

The repository is a catalog and package distribution surface. It does not run
plugin code in the Flowpan process. Each package is declarative and is checked
by the Flowpan plugin host before it can be installed.

## Layout

```text
plugins/
  index.json
  <package-dir>/
    manifest.json
```

`<package-dir>` 只是仓库内的组织目录，目录名可以包含前缀（例如
`flowpan.strm-url`）；真正的插件 ID 以 `manifest.json` 中的 `id` 为准。

The host pins every install to a Git commit, validates the manifest and stores
the installed package under `/config/plugins/packages`. Plugin configuration
and state are stored separately under `/config/plugins.db` and
`/config/plugins/data`.

Remote WASM packages use a ZIP with this minimum layout:

```text
package.zip
  manifest.json
  bin/plugin.wasm
```

The catalog manifest must set `runtime.kind` to `wasm`, point `runtime.module`
at the module path, and include a same-repository HTTPS package URL, its
SHA-256 and a 40-character commit SHA. The host verifies all three values and
the archive paths before storing the release; it does not execute the module
during installation.

## Local development

Use a local HTTP server to inspect the index during development, then publish
it to GitHub before adding it in Flowpan. The Flowpan host accepts GitHub
repository URLs and `raw.githubusercontent.com` index URLs; arbitrary
third-party hosts are rejected by design.
