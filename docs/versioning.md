# Versioning

isola uses [Semantic Versioning](https://semver.org/) on a single release line.
The version number is chosen when a release is made. Nothing in the source tree
changes; the git tag is the only place the version is stored.

## Where the version lives

- The annotated tag `vX.Y.Z` is the version. `release.yml` writes the pushed
  tag, without its `v`, into `pkg/version.Version`.
- `backend/scripts/build.sh` gets the same values from
  `git describe --tags --always --dirty`, and `backend/Dockerfile` from
  `git describe --tags --always`. Both report the nearest tag, plus the commits
  since it when `HEAD` has no tag. For example, `describe` returns
  `v1.5.2-3-gabc1234` and the stored version drops the leading `v`. `build.sh`
  adds `-dirty` when there are uncommitted changes.
- A plain `go build` reports `dev`/`unknown`, and `frontend/package.json` stays
  at `0.0.0`. Do not change either for a release.

`GET /api/config`, the landing-page footer and the viewer's debug info show
these values. See [Binaries → Version stamps](binaries.md#version-stamps).

## Choosing the number

Ask what a user, operator or API client will notice after upgrading. The
biggest change in the release decides the version number.

| The release… | Bump | Examples |
| :--- | :--- | :--- |
| Removes or renames something consumers rely on: a route, response field, error code, config key, env var, MCP tool, WebSocket input message, release asset name — or stops supporting a platform it used to support | **MAJOR** | Removing the deprecated `POST /api/sessions/{id}/share` route or a field from the network dump; renaming the `isola-<os>-<arch>-v<version>.tar.gz` assets that `scripts/install.sh` downloads; dropping an architecture from the release matrix |
| Adds a capability that did not exist | **MINOR** | A new endpoint or MCP tool, a new config key, a viewer feature, a new input message type |
| Corrects existing behaviour: bug fixes, the output of an existing feature, performance, dependency refresh (including security fixes), docs | **PATCH** | Regrouping the resource graph by page; the arrival-window fix for the stream signal |
| Changes nothing a user can observe (refactor, tests, CI, internal docs) | **none** | No release, no tag |

Rules of thumb:

- **Reworking an existing feature is a fix.** If the feature already existed and
  now works correctly or more clearly, it is PATCH, even if the output looks
  different.
- **Changes to what clients depend on count more.** Changing a default, an
  error code, a field name or an isolation guarantee is at least MINOR, because
  clients rely on it. Removing one is MAJOR.
- **Raising a minimum version breaks compatibility.** A new minimum Docker,
  Node, Chromium, kernel or browser version that stops a working host from
  running isola is MAJOR. One that only affects hosts already outside the
  documented requirements is MINOR.
- **Tags never change.** Never move, reuse or delete a published tag. Fix a
  broken release with the next PATCH.
- **Release when needed**, one release per batch of user-facing changes.
  Security fixes do not wait for a feature.

The date in the CHANGELOG heading is the day the tag is pushed.

## Cutting a release

1. Every user-facing change already has an entry under `## [Unreleased]` in
   [`CHANGELOG.md`](../CHANGELOG.md). Each entry says what changed for the
   reader in one or two lines, without implementation details.
2. Pick `X.Y.Z` with the table above and commit `chore(release): X.Y.Z` that
   inserts `## [X.Y.Z] - YYYY-MM-DD` between `## [Unreleased]` and the entries.
   The entries stay where they are. In the link block at the bottom, add
   `[X.Y.Z]` and re-point `[Unreleased]` at `compare/vX.Y.Z...HEAD`.
3. Preview the release notes `release.yml` will publish. It runs this same
   script, so otherwise a wrong section is only noticed by users:
   ```bash
   node scripts/changelog-section.mjs vX.Y.Z
   ```
   Run it after step 2. Before the section exists, the script uses
   `## [Unreleased]` and prints a warning.
4. Push the commit, then the tag:
   ```bash
   git push origin main
   git tag -a vX.Y.Z -m "isola vX.Y.Z"
   git push origin vX.Y.Z
   ```
5. Pushing `main` starts `ci`. The tag starts `release` (four archives plus
   `checksums.txt`, all built on one runner) and `publish-browser-image` (the
   sandbox image for amd64 and arm64, each built on its own runner, then
   combined under one tag). Before announcing, all three must pass and the
   release must have all five files:
   ```bash
   gh run list --branch vX.Y.Z                     # release + publish-browser-image
   gh run list --workflow ci.yml --branch main --limit 1
   gh release view vX.Y.Z --json assets
   ```

`.github/workflows/release.yml` depends on three names: the `v*` tag format, the
`cmd/single-user` package name and the `pkg/version` ldflags target. Renaming any
of them changes what pushing a tag does.
