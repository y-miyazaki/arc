# Release Guide

This document describes how to create releases for ARC using the automated release workflow.

## Overview

ARC uses [GoReleaser](https://goreleaser.com/) with GitHub Actions to automate the release process. The workflow builds cross-platform binaries, generates changelogs, and publishes GitHub releases.

## Supported Platforms

Releases include binaries for:

- **Linux**: amd64, arm64
- **macOS**: amd64 (Intel), arm64 (Apple Silicon)
- **Windows**: amd64

## Release Process

Run `bash scripts/go/release.sh` on an up-to-date `main` (`--dry-run` to preview, or pass `vX.Y.Z`). It raises the patch version written in the documents and Go sources, pushes the commit and starts the release workflow. The manual steps below do the same.

The script needs `git`, an authenticated `gh`, a clean working tree, a local `main` that matches `origin/main`, and an existing `vX.Y.Z` tag. It releases only `vX.Y.Z` versions; use the manual steps for a prerelease. If the commit was pushed but the workflow did not start, run the script again with the same arguments.

### 1. Prepare for Release

Before creating a release:

1. Ensure all changes are merged to the appropriate branch
2. Update the version by hand (the workflow does not): the `version` variable in `cmd/arc/main.go`, which builds without the GoReleaser `ldflags` (for example `go install`) report, and the version in the download examples of `README.md`
3. Review recent commits for changelog

### 2. Trigger Release Workflow

#### Via GitHub UI

1. Go to **Actions** → **on-cd-wd-go-releaser**
2. Click **Run workflow**
3. Fill in the parameters:
   - **version**: Semantic version (e.g., `v1.0.0`, `v1.1.0-beta.1`)
   - **create_tag**: Auto-create git tag if it doesn't exist
4. Click **Run workflow**

#### Version Format

Follow [Semantic Versioning](https://semver.org/):

```
vMAJOR.MINOR.PATCH[-PRERELEASE]
```

Examples:

- `v1.0.0` - Stable release
- `v1.1.0` - New features
- `v1.0.1` - Bug fixes
- `v1.2.0-beta.1` - Beta release
- `v2.0.0-rc.1` - Release candidate

### 3. Monitor Workflow

1. Watch the workflow execution in GitHub Actions
2. Check for any errors in the build process
3. Review the generated artifacts

### 4. Verify Release

After the workflow completes:

1. Go to **Releases** page
2. Review the release notes and changelog
3. Download and test binaries for your platform
4. Verify checksums match

## Release Artifacts

Each release includes:

- **Binaries**: Pre-compiled for all supported platforms
- **Archives**: `.tar.gz` (all platforms)
- **Checksums**: SHA256 checksums file (`checksums.txt`)
- **Signature**: cosign bundle for the checksum file (`checksums.txt.sigstore.json`)
- **SBOMs**: one per archive (`*.sbom.json`)
- **Source code**: Automatic GitHub archive

## Changelog Generation

The changelog is automatically generated from git commits:

- **Features**: Commits starting with `feat:`
- **Bug Fixes**: Commits starting with `fix:`
- **Security**: Commits starting with `security:`
- **Performance**: Commits starting with `perf:`
- **Others**: any other commit that is not excluded, including scoped prefixes such as `fix(ecs):`

Excluded from changelog:

- `docs:`, `test:`, `chore:`, `ci:`, `refactor:`, `style:` (without a scope)
- Merge commits

## Manual Release (Advanced)

If needed, you can create releases manually:

```bash
# Install tools
mise install

# GoReleaser also needs cosign (signing) and syft (SBOM), which mise.toml does not provide.
# Install them yourself, or add --skip=sign,sbom to leave out the signature and the SBOMs.

# Create and push tag
git tag -a v1.0.0 -m "Release v1.0.0"
git push origin v1.0.0

# Run GoReleaser
export GITHUB_TOKEN="your-github-token"
goreleaser release --clean
```

## Troubleshooting

### Tag Already Exists

The workflow does not recreate an existing tag, whatever `create_tag` is. GoReleaser then fails if the ref the workflow runs on is not at the tagged commit:

- Run the workflow from the tag itself (**Use workflow from** → the tag)
- Or, if the tag is wrong and no release uses it, delete it: `git tag -d v1.0.0 && git push origin :refs/tags/v1.0.0`

### Build Failures

Common issues:

- **Go version mismatch**: The workflow reads the Go version from go.mod; check the `go` directive there
- **Dependency errors**: Ensure `go.sum` is up to date
- **Tests**: The release workflow does not run tests. Check that `on-ci-push-go` passed on the commit you release

### Release Not Published

`.goreleaser.yaml` sets `draft: false`, so releases are published directly. If a release is missing, check the workflow run logs.

## Security

### GitHub Token

The workflow uses `secrets.GITHUB_TOKEN`:

- Automatically provided by GitHub Actions
- Has write access to create releases and tags
- Scoped to the repository only

### Signing (Optional)

Releases are signed with cosign keyless signing (the `signs` section in `.goreleaser.yaml`): the checksum file gets a `.sigstore.json` bundle. No GPG key is needed.

## References

- [GoReleaser Documentation](https://goreleaser.com/)
- [Semantic Versioning](https://semver.org/)
- [GitHub Releases](https://docs.github.com/en/repositories/releasing-projects-on-github)
