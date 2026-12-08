// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { source } from '@/lib/source';
import { docsVersions } from '@/lib/docs-version';
import { i18n } from '@/lib/i18n';
import { exportDocument } from '@/lib/docs-export';
import { docsBuildContext } from '@/lib/docs-routing.mjs';
import manifest from '../../../../docs-versions.json';

export const dynamic = 'force-static';

export function generateStaticParams() {
  return i18n.languages.flatMap((lang) => [
    ...docsVersions.map(({ id }) => ({ path: [lang, id, 'index.json'] })),
    ...source.getPages(lang).map((page) => {
      const [version, ...slug] = page.slugs;
      const id = slug.join('/') || 'index';
      return { path: [lang, version, ...`${id}.md`.split('/')] };
    }),
  ]);
}

export async function GET(_request: Request, { params }: { params: Promise<{ path: string[] }> }) {
  const { path: [lang, version, ...rest] } = await params;
  const pages = source.getPages(lang).filter((page) => page.slugs[0] === version);
  if (rest.join('/') === 'index.json') {
    const documents = await Promise.all(pages.map((page) => exportDocument(page, lang)));
    return Response.json({
      schemaVersion: 1, version, language: lang, visibility: 'public',
      build: docsBuildContext(manifest),
      documents: documents.map(({ metadata }) => metadata),
    });
  }
  const id = rest.join('/').replace(/\.md$/, '');
  const page = pages.find((page) => (page.slugs.slice(1).join('/') || 'index') === id);
  if (!page) return new Response('Document not found', { status: 404 });
  const { markdown } = await exportDocument(page, lang);
  return new Response(markdown, { headers: { 'Content-Type': 'text/markdown; charset=utf-8' } });
}
