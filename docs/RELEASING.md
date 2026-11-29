# Preparing and distributing Gitbuddy

Gitbuddy uses **publish → build → attach assets**. Publish a `vX.Y.Z` release
in the GitHub Release editor with your own title and release notes. The tag
selects the executable version, and [GitHub Releases](https://github.com/matthewmorek/gitbuddy/releases)
is the canonical changelog. GitHub shows the release immediately. Wait for the
**Release** workflow to succeed and `SHA256SUMS` to appear before installing it.
The workflow does not create tags or releases, edit release metadata or update
installed copies.

## Public installer endpoint

The user-facing entrypoint is
`https://matthewmorek.github.io/gitbuddy/install.sh`. GitHub Pages serves the
current `scripts/install.sh` from **main**, independently of individual application
release assets. No version manifest, custom update service, package manager or
second downloaded bootstrap script is needed.

The small `sh` entrypoint follows the function-definitions-first, final-call
pattern used by [rustup](https://github.com/rust-lang/rustup/blob/cdba254727319c07d6485f6fe10f3f4642e98885/rustup-init.sh)
and [uv](https://docs.astral.sh/uv/reference/installer/).
It hands the buffered implementation to Bash at `/bin/bash`, retaining the
existing safe-replacement checks instead of rewriting them for another shell.
Newline-delimited stages work in pipes and logs; a suitable terminal gets color.
`NO_COLOR` or `TERM=dumb` disables color. No full-screen UI, background spinner,
interactive prompt or shell-profile edit is involved.

Installer verification must pass on both macOS and
Linux before packaging the unchanged `install.sh` and a small `index.html`.
Pull requests can verify/package but cannot deploy. Only successful verification
on this repository's **main** can
deploy, with separate `pages: write` and `id-token: write` permissions in the
`github-pages` environment. Branch pushes still never create application releases.

Before the first deployment, a maintainer must explicitly enable **Settings →
Pages → Build and deployment → Source: GitHub Actions**. The workflow does not
enable Pages or change repository settings itself. Confirm the HTTPS endpoint
returns the exact tested script after deployment. An offline package check is
not proof that Pages has been enabled or the URL works.

Piping an installer executes remote code. The end-of-file call limits accidental
execution of an incomplete body, but does not authenticate it or prove the
HTTP transfer succeeded. Ordinary pipeline status may conceal a failed download.
Keep the README's download/inspect/run alternative. Checksums fetched from the
same host do not protect against compromised distribution.

## Early-release history

- First public prerelease: `0.1.1`, tag `v0.1.1`, display title `0.1.1-beta`.
  The failed, unpublished `v0.1.0` tag is retained unchanged. The `-beta` suffix
  is a display title, not the executable version or tag. Changing a manifest is
  not publication.
- The first release was **unsigned and not notarized**, by maintainer choice.
- The published `0.1.1` prerelease remains macOS arm64 only. The `0.1.2`
  candidate adds Linux x86_64 (`linux/amd64`, `uname -m` `x86_64`), initially
  targeting Ubuntu/GNU utilities.
- The maintainer reported a successful downloaded macOS installation and immediate
  launch of `0.1.1`. That check did not establish the installed upgrade/restart path.

## Local preparation

Confirm the checkout and its remote match `matthewmorek/gitbuddy` and choose the
intended tag explicitly. Before 1.0, use patches for compatible fixes and minors
for features or documented breaking changes. Use a fresh stable `vX.Y.Z` tag;
never move or reuse a release tag.

Plain `go build ./cmd/gitbuddy` and `python3 scripts/build.py` produce
development binaries that report `gitbuddy dev` with `--version` and cannot
self-update. That version is fixed, with no Git or network lookup. The Python
builder works offline from cached dependencies and disables Go's VCS stamping.
For a direct Go build without VCS stamping, use
`go build -buildvcs=false ./cmd/gitbuddy`.

The Python builder packages a native binary as `dist/gitbuddy-dev-<target>`
(for example, `dist/gitbuddy-dev-darwin-arm64`). To smoke-test it, pass it to
`python3 scripts/smoke-terminal.py --binary` without `--tag`. With neither
option, the smoke test compiles and runs a source build itself.

Release work requires the **exact Go version in `go.mod`** (currently 1.26.7),
Git and Python 3. On Linux, run the full checks once and resolve both executable
dependency sets read-only before offline compilation:

```sh
go test ./...
go test -race ./...
go vet ./...
python3 -m unittest discover -s scripts
sh -n scripts/install.sh
bash -n scripts/install.sh
python3 scripts/smoke-terminal.py
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go list -mod=readonly -deps ./cmd/gitbuddy
GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0 go list -mod=readonly -deps ./cmd/gitbuddy
```

Compile both targets from that same validated source and toolchain on Linux.
Explicit targets require separate, **fresh** output directories whose parent
already exists; existing output is rejected before notices or binaries are written.
These commands also cross-compile on macOS, but that is not Linux-hosted evidence:

```sh
RELEASE_TAG=v9.8.7 # Example only; substitute the intended tag.
VERSION="${RELEASE_TAG#v}"
mkdir -p .verification
python3 scripts/build.py --release --tag "$RELEASE_TAG" --target darwin-arm64 --output .verification/darwin-arm64
python3 scripts/build.py --release --tag "$RELEASE_TAG" --target linux-amd64 --output .verification/linux-amd64
python3 scripts/check-release.py "$RELEASE_TAG" .verification/darwin-arm64 --target darwin-arm64
python3 scripts/check-release.py "$RELEASE_TAG" .verification/linux-amd64 --target linux-amd64
# Execute only on Linux x86_64:
python3 scripts/smoke-terminal.py --tag "$RELEASE_TAG" --binary ".verification/linux-amd64/gitbuddy-$VERSION-linux-amd64"
```

The [Go cross-compilation model](https://go.dev/doc/install/source) supports
`GOOS`/`GOARCH`; [disabling cgo](https://pkg.go.dev/cmd/cgo) avoids a target C
toolchain requirement. The builder fixes `CGO_ENABLED=0`, Linux baseline amd64
(`GOAMD64=v1`) and non-PIE executable output, read-only modules, offline resolution,
reproducible flags and release distribution metadata. It **never executes**
compiled output, including native output. Without `--target`/`--output`,
`python3 scripts/build.py --release --tag "$RELEASE_TAG"` builds the native target in `dist`.
Runtime version/license/PTY checks remain a separate required step.

On macOS arm64, transfer the **original** Darwin bundle from the Linux build into
`artifacts/darwin-arm64` (do not rebuild). Check it before restoring the downloaded
binary's executable bit:

```sh
RELEASE_TAG=v9.8.7 # Use the same tag as the Linux build.
VERSION="${RELEASE_TAG#v}"
python3 scripts/check-release.py "$RELEASE_TAG" artifacts/darwin-arm64 --target darwin-arm64
chmod 755 "artifacts/darwin-arm64/gitbuddy-$VERSION-darwin-arm64"
python3 scripts/smoke-terminal.py --tag "$RELEASE_TAG" --binary "artifacts/darwin-arm64/gitbuddy-$VERSION-darwin-arm64"
go test ./internal/preferences ./internal/gitrepo ./internal/updater
python3 scripts/test_install.py -v
```

These focused macOS checks exercise native config-directory handling, Unix Git
process handling, updater ownership/permissions and replacement, and the installer
with real macOS utilities. The full Go suite/race/vet, whole Python suite, module
inventory and source PTY run only on Linux. The downloaded release-binary PTY
checks `--version`, `--licenses` and terminal behavior without Go/Bun/Node on PATH.
Go package tests compile test executables, not a replacement release binary.

After Linux verification and macOS execution pass, assemble the **original**
two bundles on Linux:

```sh
python3 scripts/assemble-release.py "$RELEASE_TAG" --darwin-arm64 .verification/darwin-arm64 --linux-amd64 .verification/linux-amd64 --output .verification/release-bundle
python3 scripts/check-release.py "$RELEASE_TAG" .verification/release-bundle
```

Assembly requires fresh output, validates both target bundles and identical
common files, and retains partial output on failure. The single notice file covers
the union of both platforms' executable dependencies. The complete release has
exactly five assets: the two platform binaries, `SHA256SUMS`,
`THIRD_PARTY_NOTICES.txt` and `install.sh`.

`check-release.py` is read-only. It uses the supplied tag to verify the exact
checksum entries, regular asset files and their bytes. It does not read release
notes, execute the artifact or contact GitHub. Old build files in `dist` are
ignored, never uploaded by the workflow's explicit asset list.

The build uses `CGO_ENABLED=0`, embeds palettes and dependency notices, and requires
no separate UI dynamic library. `--licenses` prints the inventory. Repository Bun
preload/config and `.env` files are never loaded by the Go app.
Build preparation stays offline after dependencies are resolved by `go test`.
The notice inventory reads only modules supplying executable packages; metadata
for unused dependencies (such as upstream tests) need not be cached.
The binary smoke test runs outside the source directory without Go/Bun/Node on PATH,
at two terminal sizes and theme modes. This is not human visual/accessibility,
download or Gatekeeper verification.

## Publish, then verify delivery

1. Review and verify the candidate, then ensure the exact commit is reachable
   from **main** and contains this workflow. Confirm GitHub's **Immutable
   releases** setting is off: a published immutable release cannot accept
   assets afterward, and CI will not change the setting.
2. In the GitHub Release editor, choose a fresh `vX.Y.Z` tag and the intended
   commit on **main** (or select an existing matching tag at that commit). Enter
   the title and notes, choose the prerelease/latest settings, then click
   **Publish release**. Tag pushes, drafts, and later edits do not start the
   build. For a routine stable release, publish as stable and mark it latest if it
   should be the default install/update candidate. For a distribution trial,
   publish as a prerelease using the same stable tag format, verify the attached
   assets and hosted behavior, and promote manually without rebuilding.
3. In **Actions → Release**, check that the run matches the tagged commit. The
   read-only jobs validate the event/tag/main ancestry, compile both binaries,
   and smoke-test Linux x86_64 and the exact transferred binary on macOS arm64.
   The final job downloads both original artifacts by ID, assembles and verifies
   the complete bundle, and then attaches it. Only this job has `contents: write`.
   It checks the numeric event release ID, tag, and the live tag object's full
   ID before and after uploads. It never changes release metadata or Git refs.
   Do not retarget the release or change its assets while CI is uploading.
4. Check that the final job passed and the two binaries, notices, installer, and
   `SHA256SUMS` (uploaded last) are attached. While assets are still pending,
   the release is visible; installers or updates that select it may fail and
   leave the current installation in place. Test actual hosted installation,
   upgrade and rollback. Local smoke checks do not prove download or Gatekeeper
   behavior. Do not disable Gatekeeper or remove quarantine to pass a trial.

### Recover a partial upload

For a transient failure after the upload job started attaching assets, rerun
the failed job for the same published release and tag. It retains existing
assets and skips expected names only when GitHub reports the uploaded state,
byte size and SHA-256 digest matching the verified bundle. A complete matching
release is a no-op. A moved tag, immutable release, `starter` asset, unconfirmed
or conflicting digest, or a checksum manifest with a missing payload stops CI
without replacing or deleting anything.

If it stops, download the run's `gitbuddy-<tag>-verified-bundle-<attempt>`
artifact while retained. Validate it with
`python3 scripts/check-release.py "$RELEASE_TAG" /path/to/bundle` and confirm the
release ID, commit and tag object ID recorded in the validation job log. Compare
the existing asset names and actual bytes with that exact bundle. Only after
confirming they match, attach missing files to that same release manually, with
`SHA256SUMS` last if it is absent. If the existing assets or release identity
cannot be reconciled, stop; do not overwrite, move the tag, or use artifacts from
a different build. If source needs a fix, publish a new version from the corrected
commit instead.

GitHub workflow artifacts do not preserve executable permission bits. For a manually
downloaded binary, verify checksums before explicitly making it executable. The
installer performs checksum verification before its own `chmod` and version check.
The existing v4 [artifact upload/download contract](https://docs.github.com/en/actions/tutorials/store-and-share-data)
uses immutable attempt-specific names and exact IDs; downloads without a run ID/token
select the current run. macOS does not reupload its permission-adjusted copy;
the published release uses the original Linux-produced bytes.

### Hosted prerelease trial

After the assets have been attached to a prerelease, download and inspect its
pinned installer. The commands below illustrate the historical `v0.1.1` trial;
substitute the tag and version being tested:

```sh
curl -q --proto '=https' --proto-redir '=https' --tlsv1.2 -fL \
  https://github.com/matthewmorek/gitbuddy/releases/download/v0.1.1/install.sh \
  -o install-gitbuddy.sh
bash install-gitbuddy.sh --help
# After inspection, isolate this trial from your normal installation:
bash install-gitbuddy.sh --version 0.1.1 --install-dir "$HOME/.local/gitbuddy-trial/bin"
"$HOME/.local/gitbuddy-trial/bin/gitbuddy" --version
"$HOME/.local/gitbuddy-trial/bin/gitbuddy" /path/to/repository
```

Check real macOS security behavior, terminal startup/quit, themes and Git reads;
repeat the install to verify the current-version no-op. When testing subsequent
releases as prereleases, also test upgrading from the previous stable version and
explicitly rolling back.
Offline tests cover failures preserving the old binary/configuration, but do not
substitute for this hosted test. Record the tested release asset hashes and platform.

If promoting that prerelease, only after these checks explicitly edit the same
release to clear **prerelease** and mark it **latest**. Do not rebuild or replace
the verified assets during promotion. Then check the unpinned installation path below; report failures rather
than automatically replacing assets, republishing or discarding the previous release.

## Install, update and rollback

For the latest stable release, once its assets are attached:

```sh
curl -fsSL https://matthewmorek.github.io/gitbuddy/install.sh | sh
```

For inspection first, download the Pages script to `install-gitbuddy.sh`, stop on
download failure, read it and run `sh install-gitbuddy.sh` with the same flags.
Versioned release installers remain unchanged; older Bash-only installers must
be saved and run using Bash. Publishing the Pages script does not replace any
release asset or change its checksum.

Rerun to update. Default destination is `~/.local/bin/gitbuddy`; Linux needs
Bash at `/bin/bash`, `curl`, working Git, GNU `stat`, `sha256sum` and common
utilities. No Go, Python or Node is needed to install or run the app. The installer makes
no sudo, profile, background-service or quarantine changes.
An absolute `--install-dir` overrides it. Add the directory to PATH yourself if
needed. The installer resolves one latest tag and pins all downloads to it, verifies
SHA-256 and executable version, then replaces the old binary on the same filesystem.
An unavailable release, corrupt download or failure before replacement preserves
the existing executable and preferences. Checksums do not defend against a
compromised release host.

Release builds also support **Ctrl+P → Check for updates / Install update**.
The app performs one nonblocking stable-release check after startup; choosing
**Install update** with Enter starts installation directly. It verifies pinned
downloads and replaces only a safe user-owned regular `gitbuddy` executable on
macOS arm64 or Linux x86_64, never a development build or symlink.
Unsafe/nonstandard installations receive manual guidance.
Installation and Git mutations cannot overlap. Quit cancels downloads and waits
for installation/Git settlement; **Restart** is a separate opt-in command after
installation, executed only after terminal restoration. No daemon or preference
schema change is involved. `GITBUDDY_NO_UPDATE_CHECK=1` disables only the automatic
check, not the manual command.

Root/system and symlink installations do not self-update; preserve the installer's
owner and permission checks. SHA-256 detects corruption, not compromised-host
substitution. Older releases have no Linux assets; an explicit Linux rollback
must target a Linux-capable version.

Use a pinned installer to test a prerelease; app update discovery excludes
prereleases. A hosted Linux update/restart trial requires two Linux-capable stable
versions. Go tests cover updater networking, replacement safety and UI lifecycle
with offline fixtures, not hosted delivery or Gatekeeper acceptance.

`bash install-gitbuddy.sh --version X.Y.Z` explicitly pins a release, including a
rollback; default latest never silently downgrades. Back up preferences/themes
before a configuration-incompatible downgrade. Uninstalling or downgrading does
not reverse Git operations already performed.

## Installed updater trial

Use a previous stable installation and a newer **stable/latest** release with
all assets attached. The following versions illustrate the historical macOS
`0.1.1` → `0.1.2` trial; substitute the versions under test.

1. For the historical macOS trial, keep the working `0.1.1` installation and note
   its repository and settings.
   After the new stable release is available, relaunch `0.1.1` and confirm the
   background notice appears without taking focus or installing anything.
   Check **Ctrl+P → Check for updates** before proceeding too.
2. In the historical `0.1.1` app, choose **Install update**, confirm, and verify the
   executable now reports `gitbuddy 0.1.2`. For versions with direct installation,
   a single Enter on **Install update** must start installation without a submenu.
   The existing TUI must stay usable without an automatic restart.
3. Choose **Restart** explicitly. Confirm terminal restoration, reopening the
   same repository, preserved settings and `0.1.2` running. Active Git operations
   must settle rather than being interrupted.

Record the tested versions, platform and downloaded hashes. A local unit test
or successful release workflow is not this installed-process trial. Preserve
existing assets and report failures; do not automatically republish, downgrade
or remove the installation.

For Linux, first test a pinned installer on a native Ubuntu/GNU host once a
Linux-capable candidate is hosted; this does not exercise in-app discovery.
Complete the live Linux background/manual discovery, single-Enter install and
optional restart trial only after two Linux-capable stable versions exist.
Keep the current installation usable through the update, allow terminal and Git
work to settle before restart, and verify the same repository and preferences
afterward. Record platform, versions and downloaded hashes.
