// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { docsVersions, defaultDocsVersion, entryDocsVersion } from '@/lib/docs-version';
import { i18n } from '@/lib/i18n';

export const dynamic = 'force-static';

export function GET() {
  const indexes = docsVersions.flatMap(({ id }) => i18n.languages.map((lang) =>
    `- [${id} / ${lang}](/crater/llms/${lang}/${id}/index.json): Public documentation metadata and Markdown URLs.`,
  ));
  return new Response([
    '# Crater documentation', '',
    '> Kubernetes platform documentation for cluster users and administrators.', '',
    `Public stable release: ${defaultDocsVersion}. This build’s default entry: ${entryDocsVersion}.`,
    '`latest` is the development documentation. Select the software version and language before reading.',
    'Indexes identify translation fallbacks, source paths, initial snapshot provenance and content revisions.',
    'These documents explain concepts and procedures. Use the active form protocol for current fields and constraints, and authorized read-only tools for live cluster state.',
    '', '## Version and language indexes', '', ...indexes, '',
  ].join('\n'), { headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
}
