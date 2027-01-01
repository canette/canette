import { appName, llmsNotice, siteUrl } from '@/lib/shared';
import { getPageMarkdownUrl, source } from '@/lib/source';
import { llms } from 'fumadocs-core/source';

export const revalidate = false;

// Generated from the Go types by tools/canette-schema, served from public/schema.
const SCHEMAS = `
## JSON Schemas

- [canette.yaml](https://canette.dev/schema/canette.json): every canette.yaml field with its type, allowed values and description
- [canette-template.yaml](https://canette.dev/schema/canette-template.json): the template file format, including the per-app canette.yaml fields
`;

const index = llms(source, {
  // Link to each page's markdown instead of its HTML.
  renderUrl: (item) => {
    const page = source.getNodePage(item);
    return page ? `${siteUrl}${getPageMarkdownUrl(page).url}` : item.url;
  },
});

export async function GET() {
  // llms.txt expects a blockquote right under the title.
  const body = index.index().replace(/^# .*\n/, `# ${appName}\n\n${llmsNotice}\n`);
  return new Response(`${body.trimEnd()}\n${SCHEMAS}`);
}
