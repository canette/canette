// Resolve {{apps.<originalSlug>.slug}} references using the map of original → chosen slugs.
export function resolveTemplateVars(
  value: string,
  slugMap: Record<string, string>,
): string {
  return value.replace(/\{\{apps\.([^.}]+)\.slug\}\}/g, (_, originalSlug) => {
    return slugMap[originalSlug] ?? originalSlug
  })
}

// Returns true if the value contains any unresolved template variable references.
export function hasTemplateVars(value: string): boolean {
  return /\{\{apps\.[^.}]+\.slug\}\}/.test(value)
}

// Build a slug map from an array of { originalSlug, chosenSlug } entries.
export function buildSlugMap(
  entries: Array<{ originalSlug: string; chosenSlug: string }>,
): Record<string, string> {
  return Object.fromEntries(entries.map(({ originalSlug, chosenSlug }) => [originalSlug, chosenSlug]))
}

// ── value_from ───────────────────────────────────────────────────────────────
// The API parses and renders these expressions (apps/api/src/services/secret-refs.ts).
// This only finds the references in one the API has already accepted.

const VALUE_FROM_REF = /\{\{(\s*apps\.)([a-z0-9-]+)(\.(?:slug|secrets\.([A-Z_][A-Z0-9_]*))[^}]*)\}\}/g

// An example for placeholders and hints.
export const VALUE_FROM_EXAMPLE =
  "postgres://app:{{apps.db.secrets.POSTGRES_PASSWORD | urlencode}}@{{apps.db.slug}}:5432/app"

// Points the references at the slugs chosen in the wizard.
export function rewriteValueFromSlugs(valueFrom: string, slugMap: Record<string, string>): string {
  return valueFrom.replace(
    VALUE_FROM_REF,
    (_, before: string, slug: string, after: string) => `{{${before}${slugMap[slug] ?? slug}${after}}}`,
  )
}

// The value as it will look, with every secret masked.
export function previewValueFrom(valueFrom: string, slugMap: Record<string, string>): string {
  return valueFrom.replace(
    VALUE_FROM_REF,
    (_, _before: string, slug: string, _after: string, key?: string) => (key ? "••••••••" : (slugMap[slug] ?? slug)),
  )
}

// The secrets an expression uses, by original template slug.
export function valueFromSecrets(valueFrom: string): Array<{ slug: string; key: string }> {
  return [...valueFrom.matchAll(VALUE_FROM_REF)].flatMap(([, , slug, , key]) => (key ? [{ slug, key }] : []))
}
