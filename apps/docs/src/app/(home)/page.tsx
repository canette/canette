import Link from "next/link"
import { InstallSnippet } from "@/components/install-snippet"
import { CanetteLogo } from "@/components/canette-logo"
import type { Metadata } from "next"
import type { ReactNode } from "react"
import { builderCard, features, platformCard, quickstart, steps } from "@/data/features"

function AudienceCard({
  title,
  intro,
  tags,
  children,
}: {
  title: string
  intro: string
  tags: string[]
  children: ReactNode
}) {
  return (
    <div className="flex flex-col gap-5 rounded-xl border border-border bg-card p-6">
      <div>
        <h3 className="text-sm font-medium text-muted-foreground">{title}</h3>
        <p className="mt-1 text-xl font-semibold tracking-tight">{intro}</p>
      </div>
      <div className="flex-1 rounded-lg border border-border bg-background p-4">{children}</div>
      <div className="flex flex-wrap gap-2">
        {tags.map((t) => (
          <span
            key={t}
            className="rounded-full border border-[#ffdc64]/25 bg-[#ffdc64]/5 px-2.5 py-0.5 text-xs text-[#ffdc64]"
          >
            {t}
          </span>
        ))}
      </div>
    </div>
  )
}

export const metadata: Metadata = {
  title: "canette: self-hosted deploys for everyone who builds",
  description:
    "canette is an open-source internal PaaS for Kubernetes. Anyone in your company can deploy the apps they build, from a Git push or an AI agent, inside the cluster you already run.",
}

export default function HomePage() {
  return (
    <main>
      {/* Hero */}
      <section className="mx-auto max-w-6xl px-6 pt-24 pb-20">
        <div className="grid grid-cols-1 gap-12 lg:grid-cols-2 lg:items-center">
          {/* Left: text */}
          <div className="flex flex-col gap-6">
            <span className="inline-flex w-fit items-center rounded-full border border-[#ffdc64]/30 bg-[#ffdc64]/10 px-3 py-1 text-xs font-medium text-[#ffdc64]">
              Open-source internal PaaS for Kubernetes
            </span>
            <h1 className="text-4xl font-bold tracking-tight lg:text-5xl leading-tight">
              Self-hosted deploys
              <br />
              for everyone who builds
            </h1>
            <p className="text-lg text-muted-foreground leading-relaxed">
              canette turns a Git repository into a running app with its own
              URL, inside the Kubernetes cluster you already operate. It's
              ideal for the internal tools, dashboards, services and demos
              people across your company build and rely on, whether they push
              the code themselves or let an agent do it. No Dockerfile, YAML or
              Kubernetes knowledge needed.
            </p>
            <div className="flex flex-wrap gap-3">
              <Link
                href="/docs"
                className="inline-flex items-center gap-1.5 rounded-md bg-[#ffdc64] px-5 py-2.5 text-sm font-semibold text-black hover:bg-[#f5d050] transition-colors"
              >
                Get started
                <svg
                  width="14"
                  height="14"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="2.5"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <line x1="5" y1="12" x2="19" y2="12" />
                  <polyline points="12 5 19 12 12 19" />
                </svg>
              </Link>
              <a
                href="https://github.com/canette/canette"
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1.5 rounded-md border border-border px-5 py-2.5 text-sm font-medium hover:bg-card transition-colors"
              >
                GitHub
                <svg
                  width="14"
                  height="14"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="2"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6" />
                  <polyline points="15 3 21 3 21 9" />
                  <line x1="10" y1="14" x2="21" y2="3" />
                </svg>
              </a>
            </div>
            <InstallSnippet />
          </div>

          {/* Right: logo with glow */}
          <div className="relative hidden items-center justify-center py-8 lg:flex">
            <div className="absolute h-64 w-64 rounded-full bg-[#ffdc64]/8 blur-3xl" />
            <CanetteLogo className="relative h-72 w-auto drop-shadow-2xl" />
          </div>
        </div>
      </section>

      {/* Audiences */}
      <section className="border-t border-border">
        <div className="mx-auto max-w-6xl px-6 py-20">
          <h2 className="mb-12 text-center text-2xl font-bold tracking-tight">
            Made for builders. Run by your platform team.
          </h2>
          <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
            <AudienceCard {...builderCard}>
              <div className="flex flex-col gap-3 font-mono text-xs leading-relaxed">
                {builderCard.chat.map((m, i) => (
                  <div key={i} className="flex gap-3">
                    <span
                      className={
                        m.who === "you"
                          ? "w-10 shrink-0 text-[#ffdc64]"
                          : "w-10 shrink-0 text-muted-foreground"
                      }
                    >
                      {m.who}
                    </span>
                    <span className={m.who === "you" ? "text-foreground" : "text-foreground/70"}>
                      {m.text}
                    </span>
                  </div>
                ))}
              </div>
            </AudienceCard>
            <AudienceCard {...platformCard}>
              <table className="w-full font-mono text-xs">
                <tbody>
                  {platformCard.inventory.map((r) => (
                    <tr key={r.app} className="border-b border-border/60 last:border-0">
                      <td className="py-2 text-muted-foreground">{r.team}</td>
                      <td className="py-2 text-foreground/90">{r.app}</td>
                      <td className="py-2 text-right">
                        <span className="inline-flex items-center gap-1.5 text-muted-foreground">
                          <span
                            className={`h-1.5 w-1.5 rounded-full ${
                              r.status === "building" ? "bg-[#ffdc64] animate-pulse" : "bg-emerald-400"
                            }`}
                          />
                          {r.status}
                        </span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </AudienceCard>
          </div>
        </div>
      </section>

      {/* How it works */}
      <section className="border-t border-border">
        <div className="mx-auto max-w-6xl px-6 py-20">
          <h2 className="mb-12 text-center text-2xl font-bold tracking-tight">
            How it works
          </h2>
          <ol className="grid grid-cols-1 gap-4 md:grid-cols-3">
            {steps.map((s, i) => (
              <li key={s.title} className="flex flex-col gap-2 rounded-xl border border-border p-6">
                <span className="font-mono text-sm text-[#ffdc64]">0{i + 1}</span>
                <h3 className="font-semibold">{s.title}</h3>
                <p className="text-sm text-muted-foreground leading-relaxed">{s.body}</p>
              </li>
            ))}
          </ol>
        </div>
      </section>

      {/* Features */}
      <section className="border-t border-border">
        <div className="mx-auto max-w-6xl px-6 py-20">
          <h2 className="mb-12 text-center text-2xl font-bold tracking-tight">
            What you get
          </h2>
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
            {features.map((f) => (
              <div
                key={f.title}
                className="flex flex-col gap-4 rounded-xl border border-border bg-card p-6 hover:border-[#ffdc64]/30 transition-colors"
              >
                <div className="flex h-9 w-9 items-center justify-center rounded-lg bg-[#ffdc64]/10 p-2 text-[#ffdc64]">
                  {f.icon}
                </div>
                <h3 className="font-semibold">{f.title}</h3>
                <p className="text-sm text-muted-foreground leading-relaxed">
                  {f.body}
                </p>
              </div>
            ))}
          </div>
        </div>
      </section>

      {/* Get started */}
      <section className="border-t border-border">
        <div className="mx-auto max-w-6xl px-6 py-20">
          <h2 className="mb-12 text-center text-2xl font-bold tracking-tight">
            Get started
          </h2>
          <ol className="grid grid-cols-1 gap-4 lg:grid-cols-3">
            {quickstart.map((q, i) => (
              <li
                key={q.title}
                className="flex flex-col gap-3 rounded-xl border border-border bg-card p-6"
              >
                <span className="font-mono text-sm text-[#ffdc64]">0{i + 1}</span>
                <h3 className="font-semibold">{q.title}</h3>
                <p className="text-sm text-muted-foreground leading-relaxed">{q.body}</p>
                {q.code && (
                  <pre className="overflow-x-auto rounded-lg border border-border bg-background px-4 py-3 font-mono text-xs leading-relaxed text-foreground/90">
                    <code>{q.code}</code>
                  </pre>
                )}
                <Link
                  href={q.href}
                  className="mt-auto pt-2 text-sm font-medium text-[#ffdc64] hover:underline"
                >
                  {q.link} →
                </Link>
              </li>
            ))}
          </ol>
        </div>
      </section>

      {/* Footer */}
      <footer className="border-t border-border py-8 text-center text-sm text-muted-foreground">
        Copyright © {new Date().getFullYear()} The Canette Authors
      </footer>
    </main>
  );
}
