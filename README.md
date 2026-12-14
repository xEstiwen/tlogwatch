# tlogwatch

Every Go build trusts the checksum database at sum.golang.org. The `go`
command checks the log for the modules it downloads, but no one checks it
on behalf of a module's author. If someone publishes a version of your
module that you did not release (a leaked token pushes a tag and deletes
it, or a tag is moved before the proxy fetches it), that version stays in
the log for good and nothing tells you.

tlogwatch follows the log and reports every new version of the modules
you name, flagging versions that have no matching tag in the repository.
It trusts nothing it downloads: each run proves that the log only grew
since the last run, and checks every record it reads against the signed
tree. If the log, or anything between you and it, rewrites history, the
run stops and leaves the evidence behind.

The proofs are done by `golang.org/x/mod/sumdb/tlog`, the same code the
`go` command uses.

## Install

    go install github.com/xEstiwen/tlogwatch@latest

`git` must be on the PATH for the tag check.

## Use

    tlogwatch -module github.com/you/mod -module github.com/you/mod/v2

The first run verifies the latest checkpoint, stores it in
`tlogwatch.state` and reports nothing. Each later run reads the records
added since, prints one line per new version of a watched module, and
stores the new checkpoint:

    73688240 github.com/you/mod v1.4.0 tagged
    73690112 github.com/you/mod v1.4.1 untagged

The first column is the record's index in the log. `-json` prints the
same as one JSON object per line.

For `github.com/OWNER/REPO` and `github.com/OWNER/REPO/vN`, tags are
looked up in `https://github.com/OWNER/REPO`. Any other module needs its
repository, and the tag prefix if the module is in a subdirectory:

    -module example.com/mod=https://git.example.com/mod
    -module github.com/you/repo/sub=https://github.com/you/repo,sub/

Without one, its versions are reported as `unchecked`. Pseudo-versions
are reported as `pseudo`; they have no tag to check.

| Exit | Meaning |
|------|---------|
| 0 | nothing new |
| 1 | new versions reported |
| 2 | at least one of them has no tag |
| 3 | verification failed; see `tlogwatch.state.evidence` |
| 4 | could not finish (network, git, flags, state file) |

When several apply, the highest wins. The state file only changes after a
run that verified everything, so a failed run can simply be repeated.

## Running it on a schedule

A GitHub Actions job that runs hourly and fails, which sends you mail,
whenever there is something to look at:

```yaml
on:
  schedule:
    - cron: "17 * * * *"

jobs:
  watch:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/setup-go@v7
        with:
          go-version: stable
      - uses: actions/cache/restore@v6
        with:
          path: tlogwatch.state
          key: tlogwatch-${{ github.run_id }}
          restore-keys: tlogwatch-
      - run: go run github.com/xEstiwen/tlogwatch@latest -module github.com/you/mod
      - uses: actions/cache/save@v6
        if: always()
        with:
          path: tlogwatch.state
          key: tlogwatch-${{ github.run_id }}
      - uses: actions/upload-artifact@v7
        if: failure()
        with:
          name: evidence
          path: tlogwatch.state.evidence
          if-no-files-found: ignore
```

The cache is saved even when the job fails, because a run that reports a
version has already stored its new checkpoint. If the cache is lost, the
next run starts over from the latest checkpoint and anything published in
between goes unseen.

This repository watches its own module the same way, in
[`.github/workflows/watch.yml`](.github/workflows/watch.yml).

## What it does not do

- Look at versions published before the first run.
- Check that a version's content matches the tagged source.
- Follow other logs, or verify witness cosignatures (sum.golang.org has
  none today).
- Notify anyone. It prints and exits; the scheduler does the rest.
