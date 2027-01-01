<img src="apps/docs/public/img/logo-128.png" alt="canette" width="64">

# canette

**Self-hosted deploys for everyone who builds** · [canette.dev](https://canette.dev)

canette is an open-source internal PaaS that runs inside the Kubernetes cluster you already operate. Push a repository, or ask your AI agent to deploy it, and get an internal URL. No Dockerfile, no YAML, no Kubernetes knowledge needed.

## Why canette?

More people in a company build software now: product managers, designers, analysts, support engineers, often with an AI assistant doing most of the typing. Those projects need somewhere to run. Today they end up on personal cloud accounts, on a laptop, or waiting in the platform team's ticket queue.

canette gives them a sanctioned place to run inside your own cluster. Builders get a URL in minutes. The platform team installs one Helm chart and keeps track of what runs where, even when that is dozens or hundreds of small internal apps.

### For builders

You don't need to know what a container is to use canette.

- **Connect a repo and deploy.** canette detects how to build it with [Railpack](https://railpack.com). If you have a Dockerfile, it uses that, and you can also deploy a prebuilt image.
- **Or let your agent do it.** canette's [MCP server](https://canette.dev/docs/ai-agents/mcp) lets Claude Code, Cursor, Codex and other agents create apps, deploy them, read logs and diagnose failed builds. When an app needs a secret, the agent sends you a link and you enter the value yourself, so it never passes through the agent.
- **Share it safely.** Put a password on a demo, keep a service cluster-internal, or run it on a schedule.
- **Add a database.** Templates set up Postgres, MariaDB or Valkey next to your app, with persistent storage.

### For platform teams

- **One Helm chart, in your cluster.** No external SaaS and no phoning home. Images go to an in-cluster registry or the registry you already use.
- **An inventory of every app.** Every app belongs to a team and a project, and each project gets its own namespace. Nothing ends up quietly running outside your control, and deleting an app removes everything canette created for it.
- **Your login.** Single sign-on with OIDC, Google or GitHub. You can make SSO the only way in.
- **Secure defaults.** Builds run as non-root with no Kubernetes API access and limited network egress. Secrets are encrypted at rest. Images can be scanned for vulnerabilities before they deploy, and apps can opt in to a hardened mode that meets Pod Security `restricted`.
- **Plain Kubernetes underneath.** canette creates ordinary `Deployment`, `Service`, `CronJob` and `HTTPRoute` objects, with no custom CRDs. You can inspect them with the tools you already use.

## What canette is not

- **Not your production platform.** It's built for internal tools, demos, prototypes and small services, not for customer-facing workloads that need autoscaling or multiple regions.
- **No per-PR preview environments** (yet). Each app has one URL.
- **It doesn't set up your cluster's edge.** canette uses your existing Gateway, TLS certificates and PostgreSQL. It doesn't install them.

## How it works

1. **Connect** a Git repository or a container image to a canette app, from the web UI or through your AI agent
2. **Build:** canette clones the repo and builds an image with Railpack or your Dockerfile, then optionally scans it
3. **Deploy:** the controller applies the app's `Deployment`, `Service` and `HTTPRoute` in the project's namespace
4. **Use** the app at its URL. Pushes to the branch deploy again automatically through webhooks

## Features

**Deploy**
- Git repositories (public, PAT, SSH deploy key or GitHub App) or prebuilt container images
- Automatic builds with Railpack, or your own Dockerfile
- Push-to-deploy webhooks for GitHub, GitLab and Gitea
- Web apps, cluster-internal services and scheduled jobs (CronJob)
- Persistent volumes, temporary storage and config files
- Multi-app templates, including hardened Postgres, MariaDB and Valkey examples
- Optional `canette.yaml` in the repo, with a published [JSON Schema](https://canette.dev/schema/canette.json)

**Share and operate**
- Password protection per app, with a login page for browsers and Basic auth for scripts
- Custom domains, added by an admin
- Live build and runtime logs, and CPU and memory metrics with optional Prometheus history
- Teams with owner and member roles, and Git credentials shared within a team

**Work with AI agents**
- [MCP server](https://canette.dev/docs/ai-agents/mcp) with OAuth login and a consent screen
- Tools to create and deploy apps, read build and runtime logs, metrics and scan findings, and search the canette docs
- Agents never see secret values. They ask you to enter them on a canette page

**Security**
- Login with email and password, magic link, Google, GitHub or generic OIDC, with optional SSO-only mode
- Secrets encrypted with AES-256-GCM at rest
- Builds run as non-root, with no service-account token and restricted egress
- Image vulnerability scanning with Trivy or Amazon ECR, optionally blocking deploys
- Network isolation per project namespace, and an opt-in hardened mode for app containers
- Gateway API routing, never legacy `Ingress`

---

## Requirements

- A Kubernetes cluster (EKS, GKE, bare metal, k3s, …)
- A Gateway API implementation (Traefik, Cilium, etc.) with a Gateway and TLS certificates you manage
- PostgreSQL
- Build nodes with user namespace support for rootless BuildKit, or rooted mode as a fallback
- Optional: an external container registry (canette can run one in the cluster)

See [Requirements](https://canette.dev/docs/self-hosting/requirements) for details.

---

## Documentation

See [canette.dev](https://canette.dev) for installation guides, configuration reference, and architecture documentation.

For AI-assisted development, see [AGENTS.md](./AGENTS.md).

---

## Contributing

See [CONTRIBUTING.md](./CONTRIBUTING.md) for development setup, linting, and testing instructions.

---

## License

Apache 2.0
