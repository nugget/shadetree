# Shadetree release checklist

**Preparing the next release from [v0.2.0](releases/v0.2.0.md).** Replace
`vX.Y.Z` with the chosen version before running the commands below.
The maintainer signs the tag, publishes images and deploys. A merged PR
does none of those things. Use [published releases](https://github.com/nugget/shadetree/releases)
to check what has shipped.

Keep this checklist current as changes land. Record the commit and result
beside a completed check. After choosing the candidate, record results in
the release PR so checking a box does not change the commit under test.
Reopen affected checks after a fix. For the next release, update the base
version, reset the boxes and replace the examples with the workflows at
risk. Git retains earlier runs.

## 1. Review the change since the last tag

- [ ] Review `v0.2.0..HEAD` against the [README](../README.md),
  [operator guide](install.md), [design](design.md), GoDoc and
  [OpenAPI](../internal/api/openapi.json). Identify the workflows at risk
  and explain any upgrade steps or remaining limits.
- [ ] Walk through first use from a fresh install. Check which steps
  require the CLI, which require the API and which work in the browser.
- [ ] Review changes to authorization, request bounds, log redaction,
  retries and shared browser routes. Check the impact of migrations on
  existing records, credentials and clients.
- [ ] Finalize `docs/releases/vX.Y.Z.md` in a reviewed PR. Lead with what
  a workshop can do, what still gets in the way and what guided the work.
  Start with `# Shadetree vX.Y.Z`, a blank line and the body. Check the
  committed copy with `just release-notes vX.Y.Z`. The workflow adds image
  digests and generated changes.
- [ ] Review changes from the last checked commit through the release
  candidate. Recheck affected documentation, contracts and release notes.

## 2. Rehearse the upgrade and recovery

Use isolated databases, synthetic records and disposable accounts. Keep
credentials, invitation links and private records out of the evidence.

- [ ] Run [`just install-check`](install.md#rehearse-installation-and-restore)
  on the candidate. Check the fresh install, restore, retry receipts and
  original downloads with previews offline.
- [ ] Rehearse the [upgrade](install.md#upgrading-a-rewrite-database)
  from the verified v0.2.0 image. Record its digest, stop writers and
  take a backup before migrating. Compare history, links, original bytes,
  account roles, token access and retry receipts after the upgrade.
- [ ] Restore the pre-upgrade dump to a separate database with fresh
  database credentials. Run the previous image against the restore.
  Compare records and original bytes. Reconcile credentials before
  allowing access.
- [ ] Follow [browser setup](install.md#browser-sign-in) over HTTPS.
  Enroll an administrator, invite a member and a viewer, then check
  their permissions. Confirm the viewer can read a fillup but cannot
  save one, open About or manage accounts.
- [ ] Test the affected browser workflows with a keyboard, a screen reader
  and Safari. Check retries and a multi-page PDF. Record browsers, devices
  and assistive technology tested.
- [ ] On a physical phone, resume a fillup with a photo, check it in
  history and download the original.

## 3. Freeze and verify the candidate

- [ ] On the release machine update Git and Go. With Homebrew use
  `brew update` and `brew upgrade git go`. Check `git --version` and
  `GOTOOLCHAIN=local go version`. If Go advanced, update `go.mod` and
  both Dockerfile builder tags and digests together through a tested PR.
- [ ] Check the Git signing key, the GitHub CLI account with
  `gh api user --jq .login`, the owner-only tag ruleset, required **Go CI**
  check and release immutability. Confirm the intended version is unused
  and newer than the last release.
- [ ] On clean, current `main`, record `git rev-parse HEAD`. Confirm the
  newest main or weekly run for that commit passed. Run `just ci` locally.
  Confirm the browser and native renderer tests ran and passed. The gate
  includes offline publication checks.
- [ ] **Maintainer only.** Run `just release --dry-run vX.Y.Z`. Check the
  exact commit and version. Omitting the version selects the next patch.
  If main changes, recheck the candidate.

## 4. Publish and verify

- [ ] **Maintainer only.** Run `just release vX.Y.Z` from the verified
  checkout. Record the signed tag, [workflow run](https://github.com/nugget/shadetree/actions/workflows/release.yml)
  and release URL. If the tag was pushed and a job failed, diagnose it
  and retry that run. Never move a published tag. A source fix needs a new
  version.
- [ ] Check the GitHub release against the tagged Markdown. Confirm the
  deployment references, `image.txt`, `preview.txt` and generated changes.
  Verify both images with `just verify-release vX.Y.Z` and
  `just verify-release vX.Y.Z preview`. Record both verified digests.
- [ ] Check [promotion](design.md#release-boundary) for the archive and
  renderer. Only the newest version moves the release tags. The latest
  tags move only if the commit is still the tip of main.
- [ ] **Maintainer only.** After deployment, compare **About Shadetree**
  and the startup log to the signed revision. Check sign-in, vehicle
  history, an original download and the release link. Record any follow-up.

## Between releases

To publish a development build, the owner can use `just latest --dry-run`
then `just latest` on current `main`. Alternatively run
[Latest](https://github.com/nugget/shadetree/actions/workflows/latest.yml)
as the owner with the full commit ID. These paths move `:latest` and
`:preview-latest` without creating a release. Save both digests before
[updating a running archive](install.md#choosing-an-image).
