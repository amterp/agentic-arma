# Releases

GitHub Actions builds each release from its tag. Download the archive for your platform and
`SHA256SUMS` from the same [GitHub release](https://github.com/amterp/agentic-arma/releases).

| Archive | Contents |
|---|---|
| `aarma-vX.Y.Z-windows-amd64.tar.gz` | `aarma.exe`, `@aarma/aarma_x64.dll`, and `@aarma/addons/aarma_main.pbo` |
| `aarma-vX.Y.Z-linux-amd64.tar.gz` | `aarma` for the guide, offline checks, wiki and notes lookup, game-data lookups from a dump, and workspaces for offline work |

Both archives include the project license, dependency notices, and a `VERSION` file. Extract the
archive into its own directory. On Windows, keep `@aarma` beside `aarma.exe` so `aarma launch`
can find the mod.

Run `aarma guide` for the scenario workflow. Both archives include `skills/aarma/SKILL.md`.
To load it automatically for Arma 3 scenario work, copy the `aarma` skill directory into a
skills directory your harness scans, and put the matching `aarma` executable on its `PATH`.
Use `aarma.exe` on the Windows game machine for live commands and their workspaces. The Linux
binary can show the guide and run offline checks on files it can read. `aarma check` on either
needs [HEMTT](https://hemtt.dev/installation/) on `PATH`; the archives do not include it.

## Check the download

On Linux or WSL, run this in the download directory. It checks each archive you downloaded.

```sh
sha256sum --check --ignore-missing SHA256SUMS
```

On Windows PowerShell, run `Get-FileHash -Algorithm SHA256 <archive>` and compare the result to
the matching line in `SHA256SUMS`.

`aarma --version` and the game's extension version call both return
`aarma vX.Y.Z+<full Git commit SHA>`. To read the same version from the addon, run
`hemtt utils pbo inspect @aarma/addons/aarma_main.pbo` and check the `version` property.
The release page names the commit. Use a local rebuild to check that the published bytes
match the source at that commit.

## Rebuild from the tag

Use Ubuntu 24.04 on x86-64, including Ubuntu 24.04 under WSL. Install the exact Go version in
the tag's `go.mod` from [Go downloads](https://go.dev/dl/) and put its `go` on `PATH`.
The build runs HEMTT in an empty network namespace with a fresh data directory so it uses its
bundled SQF reference. If the host restricts unprivileged namespaces, the script uses `sudo`
to create the namespace and drops back to your user before running HEMTT.

Replace `v0.1.0` in this example with the release tag. The tool setup uses `sudo` for the pinned
Ubuntu MinGW-w64 packages and checks the HEMTT download against the pinned SHA-256. The build
checks the tool versions again and Go verifies its module dependencies against `go.sum`.

```sh
git clone https://github.com/amterp/agentic-arma.git
cd agentic-arma
tag=v0.1.0
git switch --detach "$tag"
scripts/install-build-tools "$PWD/.hemttout/bin"
PATH="$PWD/.hemttout/bin:$PATH" scripts/build-release "$tag" ../rebuilt
```

Copy the downloaded `SHA256SUMS` beside the rebuilt archives as `published.SHA256SUMS`, then
run `sha256sum --check published.SHA256SUMS` there. The build normalizes archive file order,
permissions, owner IDs, and timestamps. If archive hashes differ, extract the downloaded and
rebuilt archives into separate directories and compare their contents with `diff -r`. This
checks the binaries and notices even if the host's tar or gzip encodes the archive differently.

## Cut a release

Before the first release, set a GitHub tag ruleset for `v*` that restricts updates and deletions
with no bypass. GitHub attaches the release and its assets to the tag name, so that tag must keep
pointing at the same commit. [GitHub tag rules](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/available-rules-for-rulesets)

Push an annotated `vX.Y.Z` tag for a commit that passed CI. For example:

```sh
git tag -a v0.1.0 -m v0.1.0 <tested-commit>
git push origin refs/tags/v0.1.0
```

The [Release workflow](../.github/workflows/release.yml) uploads the archives and checksums to a
draft. It checks the remote tag before the upload and again before publishing. If a run stops
after creating a draft, discard the unpublished draft before retrying. Use a new tag for a new
build.
