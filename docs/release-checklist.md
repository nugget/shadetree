# Shadetree release checklist

**Preparing v0.2.0 from v0.1.1.** The maintainer signs the tag, publishes
images and deploys. A merged PR does none of those things. Use
[published releases](https://github.com/nugget/shadetree/releases)
to check what has shipped.

Keep this checklist current as changes land. Record the commit and result
beside a completed check. After choosing the candidate, record results in
the release PR so checking a box does not change the commit under test.
Reopen affected checks after a fix. For the next release, update the
version pair, reset the boxes and replace the examples with the workflows
at risk. Git retains earlier runs.

## 1. Review the change since the last tag

- [x] Review `v0.1.1..97e0848` for the [v0.2.0 notes](releases/v0.2.0.md)
  and [operator guide](install.md). The first pass covered the browser,
  128 MiB originals, API changes, migrations 0016–0026 and request diagnostics.
- [x] Check the first-run path against the routes and OpenAPI at `97e0848`.
  Account bootstrap uses the CLI. Vehicle creation uses the API. Passkey
  enrollment, viewing history and logging a fillup have browser screens.
- [x] Check published release history. GitHub lists v0.0.8 as the last
  legacy release. The v0.0.9 tag still uses the legacy schema.
- [x] Check the revised [v0.1.0](releases/v0.1.0.md) and
  [v0.1.1](releases/v0.1.1.md) notes against their tags. The fleet API
  at `bc8194f` handled profiles. Vehicle history and the interactive API
  reference shipped at `5a9b350`. Neither release had a workshop dashboard.
- [x] Review `97e0848..2a1cdf8` against the [README](../README.md),
  [operator guide](install.md) and [design](design.md). The Accounts
  page moved during development. Removing the old redirect changed no
  exported Go contract or [OpenAPI](../internal/api/openapi.json) operation.
- [x] Review authorization, request bounds, redacted logs, retries and
  shared browser routes. At `2a1cdf8` the obsolete `/app/accounts` returns
  404. Only administrators can manage users at `/app/settings/accounts`.
- [x] Read the notes from a workshop's perspective. At `c59f943` they
  describe what the browser adds, what still needs an API client and
  how using the archive in the shop guides development.
- [x] Finalize [v0.2.0](releases/v0.2.0.md) in [#154](https://github.com/nugget/shadetree/pull/154).
  At `c59f943`, `just release-notes v0.2.0` reproduced the committed body
  after the title and blank line. The workflow adds digests and changes.
- [ ] Review any changes after `2a1cdf8` through the release commit.
  Recheck affected docs, GoDoc, API contracts and release notes.

## 2. Rehearse the upgrade and recovery

Use isolated databases, synthetic records and disposable accounts. Keep
credentials, invitation links and private records out of the evidence.

- [x] Rehearse the current setup. `just install-check` passed at `97e0848`,
  `c59f943` and `2a1cdf8`. It covered a fresh install, restore, retry
  receipts and original downloads with previews offline.
- [ ] Repeat `just install-check` on the candidate. Check the fresh install,
  restore, retry receipts and original downloads with previews offline.
- [x] Rehearse the [upgrade](install.md#upgrading-a-rewrite-database)
  from the verified v0.1.1 image
  (`sha256:1ff78fc8db0acdf447b589db9e2b3584e2afa2d31ae3f75a4f069a765681bf46`).
  Stopped writers, took a dump and ran migrations 0016–0026 at `2a1cdf8`.
  History, squawk links, original bytes, roles and retry receipts survived.
  The workshop name became public, the time zone stayed private and the
  existing administrator token could create an account.
- [x] Restore the pre-upgrade dump to a separate database with fresh
  database credentials. The same v0.1.1 image ran on schema 0015.
  Original tokens, account roles, history, file bytes and retries matched
  the archive before the upgrade to `2a1cdf8`.
- [x] Follow [browser setup](install.md#browser-sign-in) at `2a1cdf8` with
  Compose, a local HTTPS proxy and virtual passkeys in Chrome 159.
  The administrator enrolled by CLI invitation, signed back in and invited
  a member and a viewer. The member saved a fillup and opened About.
  The viewer could read the fillup, could not open About or Accounts and
  received 403 when submitting a fillup.
- [x] Check keyboard navigation, a photo draft, fillup retries and a
  multi-page PDF at `c59f943`. Chrome 159 passed the desktop and emulated
  phone workflows. The native renderer also rendered page two.
- [ ] On a physical phone, resume a fillup with a photo, check it in
  history and download the original. Check Safari and a screen reader.
  Record browsers, devices and assistive technology tested.

## 3. Freeze and verify the candidate

- [ ] On the release machine update Git and Go. With Homebrew use
  `brew update` and `brew upgrade git go`. Check `git --version` and
  `GOTOOLCHAIN=local go version`. If Go advanced, update `go.mod` and
  both Dockerfile builder tags and digests together through a tested PR.
  The rehearsal used Git 2.98.0 and Go 1.27.5. The module and both
  builders agree on the Go version.
- [ ] Check the Git signing key, the GitHub CLI account with
  `gh api user --jq .login`, the owner-only tag ruleset, required **Go CI**
  check and release immutability. Confirm the intended version is unused.
  At `c59f943`, GitHub required **Go CI**, protected `v*` tags and had no
  v0.2.0 tag or published release. The owner still needs to verify who
  can bypass the ruleset and confirm the current immutability setting.
- [ ] On clean, current `main`, record `git rev-parse HEAD`. Confirm the
  newest main or weekly run for that commit passed. Run `just ci` locally.
  Confirm the browser and native renderer tests ran and passed. The gate
  includes offline publication checks.
  Before the Accounts fix, `c59f943` passed locally and on
  [GitHub](https://github.com/nugget/shadetree/actions/runs/51705979833).
- [ ] **Maintainer only.** Run `just release --dry-run v0.2.0`. Check the
  exact commit and version. Omitting the version selects the next patch,
  which would be v0.1.2 after v0.1.1. If main changes, recheck the candidate.

## 4. Publish and verify

- [ ] **Maintainer only.** Run `just release v0.2.0` from the verified
  checkout. Record the signed tag, [workflow run](https://github.com/nugget/shadetree/actions/workflows/release.yml)
  and release URL. If the tag was pushed and a job failed, diagnose it
  and retry that run. Never move a published tag. A source fix needs a new
  version.
- [ ] Check the GitHub release against the tagged Markdown. Confirm the
  deployment references, `image.txt`, `preview.txt` and generated changes.
  Verify both images with `just verify-release v0.2.0` and
  `just verify-release v0.2.0 preview`. Record both verified digests.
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
