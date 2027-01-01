import type { ReactNode } from "react"

interface Feature {
  icon: ReactNode
  title: string
  body: string
}

function Icon({ children }: { children: ReactNode }) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      className="h-full w-full"
    >
      {children}
    </svg>
  )
}

export const builderCard = {
  title: "For builders",
  intro: "Push a repo or ask your agent. Get a URL.",
  tags: ["No Dockerfile", "Password protection", "Postgres templates", "Cron jobs"],
  chat: [
    { who: "you", text: "Deploy my sales dashboard to canette" },
    { who: "agent", text: "Your dashboard needs a key for your CRM. Paste it here: canette.example.com/…/request-secrets" },
    { who: "you", text: "Done" },
    { who: "agent", text: "Built with Railpack. Live at sales-dashboard.apps.example.com" },
  ],
}

export const platformCard = {
  title: "For platform teams",
  intro: "One Helm chart. Every app accounted for.",
  tags: ["SSO", "Image scanning", "Non-root builds", "No CRDs"],
  inventory: [
    { team: "sales", app: "sales-dashboard", status: "live" },
    { team: "support", app: "ticket-triage", status: "live" },
    { team: "design", app: "storybook", status: "building" },
    { team: "ops", app: "nightly-report", status: "cron" },
  ],
}

export const steps = [
  {
    title: "Connect",
    body: "Point an app at a Git repository or a container image, from the web UI or through your AI agent.",
  },
  {
    title: "Build",
    body: "canette builds the image in your cluster with Railpack or your Dockerfile, and can scan it for vulnerabilities.",
  },
  {
    title: "Use",
    body: "The app gets a URL on your Gateway. Every push to the branch deploys it again.",
  },
]

export const quickstart = [
  {
    title: "Install canette",
    body: "Point canette at your Gateway and base domain in a values file, then install the Helm chart.",
    code: "helm install canette oci://ghcr.io/canette/canette \\\n  --namespace canette-system --create-namespace \\\n  -f values.yaml",
    href: "/docs/getting-started/installation",
    link: "Installation guide",
  },
  {
    title: "Deploy your first app",
    body: "Sign in, create a project and connect a Git repository. canette builds it and gives it a URL.",
    href: "/docs/getting-started/first-deploy",
    link: "Your first deploy",
  },
  {
    title: "Connect your AI agent",
    body: "Add canette as an MCP server and let your agent deploy, read logs and fix failed builds.",
    code: "claude mcp add --transport http canette \\\n  https://canette.example.com/mcp",
    href: "/docs/ai-agents/mcp",
    link: "MCP server",
  },
]

export const features: Feature[] = [
  {
    icon: (
      <Icon>
        <path d="M13 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9z" />
        <polyline points="13 2 13 9 20 9" />
      </Icon>
    ),
    title: "No Dockerfile needed",
    body: "Railpack works out how to build Node, Python, Go, Ruby and more. Bring a Dockerfile or a prebuilt image when you need one.",
  },
  {
    icon: (
      <Icon>
        <path d="M12 8V4H8" />
        <rect x="4" y="8" width="16" height="12" rx="2" />
        <path d="M2 14h2" />
        <path d="M20 14h2" />
        <path d="M15 13v2" />
        <path d="M9 13v2" />
      </Icon>
    ),
    title: "Deploy from your AI agent",
    body: "The MCP server lets Claude Code, Cursor and other agents create apps, deploy, read logs and diagnose failed builds. Secret values are entered by you, never by the agent.",
  },
  {
    icon: (
      <Icon>
        <ellipse cx="12" cy="5" rx="8" ry="3" />
        <path d="M4 5v14c0 1.66 3.58 3 8 3s8-1.34 8-3V5" />
        <path d="M4 12c0 1.66 3.58 3 8 3s8-1.34 8-3" />
      </Icon>
    ),
    title: "Databases and templates",
    body: "Set up several apps at once from a template, including hardened Postgres, MariaDB and Valkey. Persistent volumes keep their data across deploys.",
  },
  {
    icon: (
      <Icon>
        <rect x="3" y="11" width="18" height="11" rx="2" />
        <path d="M7 11V7a5 5 0 0 1 10 0v4" />
      </Icon>
    ),
    title: "Share it safely",
    body: "Password-protect a demo, keep a service reachable only inside the cluster, run scheduled jobs, or add a custom domain.",
  },
  {
    icon: (
      <Icon>
        <polyline points="22 12 18 12 15 21 9 3 6 12 2 12" />
      </Icon>
    ),
    title: "Live logs and metrics",
    body: "Watch build and runtime logs live in the browser, with CPU and memory usage per app. No kubectl needed.",
  },
  {
    icon: (
      <Icon>
        <path d="M21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z" />
        <polyline points="3.27 6.96 12 12.01 20.73 6.96" />
        <line x1="12" y1="22.08" x2="12" y2="12" />
      </Icon>
    ),
    title: "Your cluster, your inventory",
    body: "canette runs inside your own Kubernetes cluster and doesn't phone home. You always know what's deployed, by which team, and where.",
  },
  {
    icon: (
      <Icon>
        <path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2" />
        <circle cx="9" cy="7" r="4" />
        <path d="M23 21v-2a4 4 0 0 0-3-3.87" />
        <path d="M16 3.13a4 4 0 0 1 0 7.75" />
      </Icon>
    ),
    title: "Your SSO, your teams",
    body: "Sign in with OIDC, Google, GitHub or email. Teams share projects and Git credentials, and SSO can be the only way in.",
  },
  {
    icon: (
      <Icon>
        <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
      </Icon>
    ),
    title: "Secure builds",
    body: "Builds run as non-root with no Kubernetes API access and limited egress. Secrets are encrypted at rest, and images can be scanned before they deploy.",
  },
  {
    icon: (
      <Icon>
        <polyline points="16 18 22 12 16 6" />
        <polyline points="8 6 2 12 8 18" />
      </Icon>
    ),
    title: "Plain Kubernetes underneath",
    body: "One Helm chart. canette creates ordinary Deployments, Services and HTTPRoutes on your Gateway, with no custom CRDs to learn or clean up.",
  },
]
