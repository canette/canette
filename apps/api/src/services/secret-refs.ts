// The value_from syntax: text with references to other apps in the same
// project, e.g.
//   postgres://app:{{apps.db.secrets.POSTGRES_PASSWORD | urlencode}}@{{apps.db.slug}}:5432/app
//
// This is the only place in the API that knows the syntax. It is pure: looking
// up and decrypting the secrets is composeSecret's job (secrets.ts).

import { ServiceError } from "./errors"

export type SecretRef = {
  // Slug of the referenced app.
  app: string
  // Key of the app's secret, or null for a reference to the app's slug.
  secret: string | null
  urlencode: boolean
}

export type SecretRefPart = string | SecretRef

const REF = /^\s*apps\.([a-z0-9-]+)\.(?:slug|secrets\.([A-Z_][A-Z0-9_]*))\s*(?:\|\s*(urlencode)\s*)?$/

const SYNTAX_HINT =
  "use {{apps.<slug>.secrets.<KEY>}}, optionally with | urlencode, or {{apps.<slug>.slug}}"

function invalid(message: string): ServiceError {
  return new ServiceError(message, "INVALID_REFERENCE", 400)
}

// Splits an expression into literal text and references. Throws when a {{…}}
// isn't a known reference, or when there is no secret reference at all: a value
// without one doesn't need composing.
export function parseSecretRefs(expression: string): SecretRefPart[] {
  const parts: SecretRefPart[] = []
  let pos = 0
  for (;;) {
    const open = expression.indexOf("{{", pos)
    if (open === -1) break
    const close = expression.indexOf("}}", open + 2)
    if (close === -1) throw invalid(`A reference is missing its closing }}: ${SYNTAX_HINT}`)
    const match = REF.exec(expression.slice(open + 2, close))
    if (!match) throw invalid(`Reference ${parts.filter((p) => typeof p !== "string").length + 1} is not valid: ${SYNTAX_HINT}`)
    if (open > pos) parts.push(expression.slice(pos, open))
    parts.push({ app: match[1]!, secret: match[2] ?? null, urlencode: match[3] !== undefined })
    pos = close + 2
  }
  if (pos < expression.length) parts.push(expression.slice(pos))
  if (!parts.some((p) => typeof p !== "string" && p.secret !== null)) {
    throw invalid("value_from must reference at least one secret, e.g. {{apps.db.secrets.POSTGRES_PASSWORD}}")
  }
  return parts
}

export function renderSecretRefs(parts: SecretRefPart[], resolve: (ref: SecretRef) => string): string {
  return parts
    .map((part) => {
      if (typeof part === "string") return part
      const value = resolve(part)
      return part.urlencode ? encodeURIComponent(value) : value
    })
    .join("")
}

// Whether the text itself contains a password, token or key where a secret
// reference belongs: in a URL (scheme://user:password@host) or after a name such
// as password= or "apiKey":. It is a guard against mistakes and can't recognize
// every credential, since the literal text is free-form.
export function hasLiteralCredential(parts: SecretRefPart[]): boolean {
  // NUL stands for a secret, which makes a value fine; a slug is just text.
  const text = parts
    .map((p) => (typeof p === "string" ? p.replaceAll("\0", "") : p.secret === null ? p.app : "\0"))
    .join("")
  const values = [
    ...text.matchAll(/:\/\/[^\s/?#@:]*:([^\s/?#@]+)@/g),
    ...text.matchAll(/(?:password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key)["']?\s*[=:]\s*["']?([^\s&;,"'}]+)/gi),
  ]
  return values.some((m) => !/^\0+$/.test(m[1]!))
}
