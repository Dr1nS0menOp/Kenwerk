# Images of every landing on main

`.github/workflows/main-images.yml` publishes `kenwerk`, `kenwerk-backup` and `kenwerk-collab` at
every push to main, tagged `main-<first 8 of the commit>` and `main`. For operators:
[upgrade.md](../operations/upgrade.md#newest-main-on-a-test-installation).

## Choices

| Choice | Why |
|---|---|
| No build cache, neither read nor written | It is the shortest proof that nothing of a pull request reaches an image. The CI job `container` builds all three without one in about 96 s (79, 14 and 3 s, run of commit `d8ba463a`), so there is little to win. A cache would also freeze the Debian updates of the backup image |
| linux/amd64 only | Under emulation the server image for both platforms took 667 s in the release of v0.2.2 and 922 s in that of v0.2.1 |
| Three builds beside each other | The server binary is compiled twice, and the run is as long as its longest build |
| `main` moves in a job of its own, one run at a time, only for the newest commit of main | Neither a slow build nor an old run started again can turn it back. All three images must be there before the first tag moves |
| No newer landing cancels an older build | A build is short, and every pushed commit keeps images of its own |
| Signed and attested as a release | About 11 s an image in the release of v0.2.2. The identity is this workflow on main, so the check of a release refuses these images |
| Nothing is deleted | See below |

**Old images.** An image on ghcr.io is several versions: the index with the tag, and beside it the
image, its attestations and its signature, which carry no `main-*` tag (seen in the manifest and the
tags of v0.2.2). Deleting only what carries nothing but a `main-*` tag would leave all of those
behind, with the layers they hold. Deleting them too means telling them from the parts of a
release, with a token that may delete a release. So nothing is deleted.

**A known edge.** GitHub keeps one waiting run in a concurrency group. An old run started again at
the wrong moment can take the place of a newer one that waits, and `main` then stays behind until
the next landing, or until that run is started again. It never goes back. GitHub's `queue: max`
would end this, but actionlint 1.7.12, the newest, refuses the key.

## Not proven before it is on main

The push to ghcr.io and its rights, the signature and the attestation, and the time on GitHub.
