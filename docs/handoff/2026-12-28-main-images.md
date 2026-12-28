# Handoff: images of every landing on main

Report: [../reports/2026-12-28-main-images.md](../reports/2026-12-28-main-images.md).

- Watch the first run of `main-images.yml` after this lands, then check one image with the
  `cosign verify` of [upgrade.md](../operations/upgrade.md#newest-main-on-a-test-installation).
- A new image of the installation: add it to the matrix in the workflow and to the list in
  `scripts/point-main.sh`.
- The images pile up. Cleaning them needs a decision on the versions without a tag.
