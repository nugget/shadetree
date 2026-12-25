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
- [ ] Review changes after `97e0848` through the proposed release commit.
  Check the [README](../README.md), [operator guide](install.md),
  [design](design.md), [OpenAPI](../internal/api/openapi.json) and GoDoc
  against the code. Resolve release blockers or describe remaining limits.
- [ ] Review new routes for authorization, request bounds, redacted logs
  and retry safety. Check that shared components replaced superseded paths
  and no compatibility aliases remain for unpublished interfaces.
- [ ] Read the notes as someone considering Shadetree for their workshop.
  Can they tell what changed since the last release, why it matters in
  the garage, where the limits are and where the project is headed?
  Keep setup and upgrade details in the [operator guide](install.md).
- [ ] Finalize `docs/releases/v0.2.0.md` in a reviewed PR. The first line
  is `# Shadetree v0.2.0`, followed by a blank line and the body.
  Check the rendered Markdown with `just release-notes v0.2.0` after
  committing it. The workflow supplies the digests and generated changes.

## 2. Rehearse the upgrade and recovery

Use isolated databases, synthetic records and disposable accounts. Keep
credentials, invitation links and private records out of the evidence.

- [x] Rehearse the current setup. `just install-check` passed with the
  application and Compose stack at `97e0848`. It covered a fresh install
  and restore with synthetic records, including offline original downloads.
- [ ] Repeat `just install-check` on the candidate. Check the fresh install,
  restore, retry receipts and original downloads with previews offline.
- [ ] Separately rehearse upgrading a disposable v0.1.1 archive. Record the
  old image digest, back up, stop old writers and check [migration impact](install.md#upgrading-a-rewrite-database).
  Review public workshop identity and admin token access. Confirm the new
  build preserves history, attachments and existing token access.
- [ ] Restore the pre-upgrade dump to a separate database with the previous
  image. Compare a record and original bytes. Reconcile credentials before
  allowing access. An older image may refuse a newer schema.
- [ ] Follow the [browser setup](install.md#browser-sign-in) through HTTPS.
  Enroll an administrator, invite a member and a viewer, then check their
  permissions. Confirm the viewer cannot save a fillup or open About.
- [ ] On a phone, resume a fillup with a photo, check it in history and
  download the original. Check keyboard navigation, a screen reader,
  Safari and a multi-page PDF. Record the browsers and devices tested.

## 3. Freeze and verify the candidate

- [ ] On the release machine update Git and Go. With Homebrew use
  `brew update` and `brew upgrade git go`. Check `git --version` and
  `GOTOOLCHAIN=local go version`. If Go advanced, update `go.mod` and
  both Dockerfile builder tags and digests together through a tested PR.
- [ ] Check the Git signing key, the GitHub CLI account with
  `gh api user --jq .login`, the owner-only tag ruleset, required **Go CI**
  check and release immutability. Confirm the intended version is unused.
- [ ] On clean, current `main`, record `git rev-parse HEAD`. Confirm the
  newest main or weekly run for that commit passed. Run `just ci` locally.
  Confirm the browser and native renderer tests ran and passed. The gate
  includes offline publication checks.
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
