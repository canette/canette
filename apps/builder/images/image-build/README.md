# canette image-build image

Pre-baked Ubuntu 24.04 image with `railpack` and `buildctl` installed at build time.
Used as the base image for canette build jobs, replacing the runtime download approach.

## Build and push

```bash
IMAGE_REPO=my-registry ./scripts/build-images.sh --push
```

Override versions via `--build-arg` or set them as ARG defaults in the Dockerfile (`RAILPACK_VERSION`, `BUILDKIT_VERSION`).

`RAILPACK_VERSION` is also baked into the image as an environment variable. `canette-build` uses it to pin the railpack BuildKit frontend to the same release (`ghcr.io/railwayapp/railpack-frontend:v<RAILPACK_VERSION>`), so a plan from the CLI is always built by the frontend it was written for. A version bump must therefore have a matching frontend tag on ghcr.io.

## Bumping Railpack and BuildKit

Renovate (`renovate.json` at the repository root) proposes the bumps, one PR per group: `railpack` (`RAILPACK_VERSION`, from the railpack GitHub releases; the e2e run fails if the matching frontend tag isn't on ghcr.io) and `buildkit` (`BUILDKIT_VERSION`, together with the buildkitd image in the chart and the docs). `scripts/check-pinned-versions.sh` fails when the files naming a BuildKit version disagree.

Both PRs get the `e2e-build` label, which runs the `Build e2e` workflow: `scripts/e2e/linux-k3s.sh --railpack --scan` builds a Node fixture with railpack, deploys it in hardened mode, checks the build used the pinned frontend, and writes the image's scan counts to the job summary. Run the workflow on main from the Actions tab for a baseline to compare with. Locally, `scripts/e2e/macos-lima.sh --railpack --scan` does the same.

Every PR that changes this Dockerfile also runs the `Railpack hardened recipes` workflow, no label needed: `scripts/e2e/railpack-hardened.sh` builds each app in `tests/fixtures/railpack` (Node.js, Next.js, Python, Go, a static site) with the pinned versions and runs it with its hardened-mode recipe from `security/hardened-mode.mdx`. The job summary shows each stack's result and base image.

A railpack bump changes the base image of every app built without a Dockerfile, so before merging one:

- [ ] The `e2e-build` run passed, and its scan numbers are no worse than on main.
- [ ] Read the [railpack releases](https://github.com/railwayapp/railpack/releases) between the two versions for breaking changes: the Debian base, default runtime versions (Node, Python, …), build-context rules.
- [ ] The `Railpack hardened recipes` check passed. If a recipe no longer works, fix it in `apps/docs/content/docs/security/hardened-mode.mdx` and in its fixture.
- [ ] If the Debian base changed, add an operator note under "Next release" in `apps/docs/content/docs/self-hosting/upgrading.mdx`: running apps get the new base on their next build, and some may need a change.
- [ ] Docs examples that install apt packages still name packages that exist in the new Debian release.

The checklist is repeated in the PR body by Renovate's `prBodyNotes`; keep the two in step.

## Pushing to an in-cluster registry via port-forward

If you are port-forwarding the in-cluster registry to `localhost:5000`:

```bash
kubectl port-forward -n canette-system svc/registry 5000:5000
```

Because the registry is HTTP-only and `docker buildx` runs BuildKit inside its own
container (`localhost` inside that container is not your Mac), use `host.docker.internal:5000`
instead of `localhost:5000`.

Write a config file and create a buildx builder with it (passing config via stdin is
unreliable on Mac and the builder will still attempt HTTPS):

```bash
cat > /tmp/buildkitd.toml <<EOF
[registry."host.docker.internal:5000"]
  http = true
  insecure = true
EOF

docker buildx rm insecure-builder 2>/dev/null || true

docker buildx create \
  --name insecure-builder \
  --driver docker-container \
  --driver-opt network=host \
  --config /tmp/buildkitd.toml \
  --bootstrap

docker buildx use insecure-builder
```

Then build and push:

```bash
IMAGE_REPO=host.docker.internal:5000 PLATFORMS=linux/amd64 ./scripts/build-images.sh --push
```

Switch back to the default builder and remove the insecure builder when done:

```bash
docker context use default
docker buildx rm insecure-builder
```

## Using the image

Set `BUILDER_IMAGE` when running the canette builder:

```bash
BUILDER_IMAGE=localhost:5000/canette-builder-image-build:latest ./bin/builder
```

In cluster, use the pull registry address instead of `localhost:5000`. This is the same address as `PULL_REPO` for the controller:

```
BUILDER_IMAGE=registry.192-168-64-2.traefik.me:32500/canette-builder-image-build:latest
```
