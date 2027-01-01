export const appName = 'canette';
export const siteUrl = 'https://canette.dev';
export const docsRoute = '/docs';
export const docsImageRoute = '/og/docs';
export const docsContentRoute = '/llms.mdx/docs';

// Set in next.config.ts, empty when the build has no git checkout.
const commit = process.env.DOCS_COMMIT;

// Tells agents which docs they are reading, in llms.txt and llms-full.txt.
export const llmsNotice = `> Documentation for the latest canette${commit ? `, built from commit ${commit}` : ''}. An older instance may lack features described here: its MCP server has the docs for its own version (search_docs and get_docs_page).`;

// fill this with your actual GitHub info, for example:
export const gitConfig = {
  user: 'canette',
  repo: 'canette',
  branch: 'main',
};
