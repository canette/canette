// Builders for API responses. Typed with the shared types, so a changed type
// fails `typecheck:test` here instead of leaving the mocks out of date.

import type { App, AppSecret, AppVolume, Deployment, EnvVar, Project, Team, User, WebhookConfig } from "@canette/types"

const NOW = "2026-01-01T12:00:00.000Z"
const timestamps = { createdAt: NOW, updatedAt: NOW }

let nextId = 1
const id = (prefix: string) => `${prefix}-${nextId++}`

export const user: User = {
  id: "user-1",
  name: "Test Builder",
  email: "builder@example.com",
  role: "developer",
  createdAt: NOW,
  hasPassword: true,
}

export const team: Team = {
  id: "team-1",
  name: "Test team",
  isPersonal: true,
  ownerId: user.id,
  memberCount: 1,
  ...timestamps,
}

export const project: Project = {
  id: "project-1",
  teamId: team.id,
  name: "Shop",
  slug: "shop",
  ...timestamps,
}

export function makeApp(overrides: Partial<App> = {}): App {
  return {
    id: "app-1",
    projectId: project.id,
    name: "Storefront",
    slug: "storefront",
    sourceType: "git",
    deploymentType: "web",
    gitUrl: "https://github.com/example/storefront",
    gitBranch: "main",
    appPath: "",
    imageUrl: "",
    imageTag: "",
    port: 3000,
    position: 0,
    runtimeHealth: "unknown",
    ...timestamps,
    ...overrides,
  }
}

export function makeDeployment(overrides: Partial<Deployment> = {}): Deployment {
  return {
    id: id("deployment"),
    appId: "app-1",
    status: "pending_build",
    commitSha: "abc1234def5678",
    commitMessage: "Add checkout",
    hasSbom: false,
    ...timestamps,
    ...overrides,
  }
}

export function makeEnvVar(key: string, value: string): EnvVar {
  return { id: id("env"), appId: "app-1", key, value, ...timestamps }
}

export function makeSecret(key: string): AppSecret {
  return { id: id("secret"), appId: "app-1", key, ...timestamps }
}

export function makeVolume(overrides: Partial<AppVolume> = {}): AppVolume {
  return {
    id: id("volume"),
    appId: "app-1",
    name: "data",
    type: "pvc",
    mountPath: "/data",
    config: { size: "1Gi" },
    ...timestamps,
    ...overrides,
  }
}

export function makeWebhook(overrides: Partial<WebhookConfig> = {}): WebhookConfig {
  return {
    appId: "app-1",
    provider: "github",
    watchPath: "",
    autoRegistered: true,
    createdAt: NOW,
    webhookUrl: "https://canette.example.com/webhooks/app-1",
    ...overrides,
  }
}
