# railpack hardened-mode fixtures

One small app per stack that railpack builds without a Dockerfile. `scripts/e2e/railpack-hardened.sh` builds each one with the railpack and BuildKit versions canette ships (read from `apps/builder/images/image-build/Dockerfile`), the way `canette-build` does, then runs it with the hardened-mode settings from its `canette.yaml`: read-only root filesystem, UID/GID 10001, all capabilities dropped, a tmpfs for each writable path, and the recipe's env. Each app answers `GET /` with `canette-hardened-<stack>`.

Each `canette.yaml` is the recipe from `apps/docs/content/docs/security/hardened-mode.mdx` for that stack. Keep them in step: a recipe added to the docs gets a fixture here.

The `Railpack hardened recipes` workflow runs the script on every PR that changes the image-build Dockerfile, so every railpack or BuildKit bump checks every recipe. The apps leave language versions unpinned, so they pick up the defaults each railpack release brings.
