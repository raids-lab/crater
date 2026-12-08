// Copyright 2026 The Crater Project Team, RAIDS-Lab
import { createHash } from 'node:crypto';
import type { ReactNode } from 'react';
import type { MDXComponents } from 'mdx/types';
import type { Nodes, Root } from 'mdast';
import { asMarkdown, md } from 'fumadocs-core/server';
import { unified } from 'unified';
import remarkParse from 'remark-parse';
import remarkGfm from 'remark-gfm';
import remarkStringify from 'remark-stringify';
import { source, resolvePageHref } from './source';
import { chartSourceUrl, chartVersionFor, getDocsVersion, resolveDocHref, versionedAssetHref } from './docs-version';
import { versionedSourceHref } from './docs-routing.mjs';

type Page = ReturnType<typeof source.getPages>[number];

export function markdownUrl(page: Page, lang: string) {
  const [version, ...slug] = page.slugs;
  return `/crater/llms/${lang}/${version}/${slug.join('/') || 'index'}.md`;
}

export async function exportDocument(page: Page, lang: string) {
  const [versionId, ...slug] = page.slugs;
  const version = getDocsVersion(versionId)!;
  const pageUrl = `/crater${page.url.replace(/\/?$/, '/')}`;
  const link = (href: string) => {
    const resolved = resolveDocHref(href, lang, version, (value) => resolvePageHref(value, page));
    if (/^\/(?!\/|crater(?:\/|$))/.test(resolved)) return `/crater${resolved}`;
    // Fragments and unresolved relative references remain usable outside the HTML page.
    if (/^(?:[a-z][\w+.-]*:|\/\/)/i.test(resolved)) return resolved;
    const target = new URL(resolved, `https://docs.invalid${pageUrl}`);
    return target.pathname + target.search + target.hash;
  };
  const chart = `Chart ${chartVersionFor(version)} ([Chart.yaml](${chartSourceUrl(version)}))`;
  const components: MDXComponents = {
    CraterChartVersionNotice: () => { asMarkdown(); return `> ${chart}\n\n`; },
    ChartBadge: () => { asMarkdown(); return `${chart}\n\n`; },
    Cards: ({ children }: { children?: ReactNode }) => { asMarkdown(); return children; },
    Card: async ({ title, href, children }: { title?: string; href?: string; children?: ReactNode }) => {
      asMarkdown();
      return `\n${href ? `[${title ?? href}](${link(href)})` : title ?? ''}\n\n${await md`${children}`}\n`;
    },
    Callout: async ({ title, type, children }: { title?: string; type?: string; children?: ReactNode }) => {
      asMarkdown();
      return md.linePrefix('> ')`${title ?? type ?? 'Note'}: ${children}`;
    },
    Mermaid: ({ chart }: { chart: string }) => { asMarkdown(); return `\n\`\`\`mermaid\n${chart.trim()}\n\`\`\`\n`; },
  };
  const processed = await page.data.getText('processed', { components });
  const processor = unified().use(remarkParse).use(remarkGfm).use(remarkStringify, { fences: true });
  const tree = processor.parse(processed) as Root;
  const visit = (node: Nodes) => {
    if (node.type === 'link' || node.type === 'definition') node.url = link(node.url);
    if (node.type === 'image') node.url = link(versionedAssetHref(node.url, versionId));
    if (node.type === 'text') node.value = versionedSourceHref(node.value, version.ref);
    if ('children' in node) node.children.forEach(visit);
  };
  visit(tree);
  const body = `# ${page.data.title}\n\n${page.data.description ? `${page.data.description}\n\n` : ''}${processor.stringify(tree)}`;
  const sourcePath = `website/content/docs/${page.path}`;
  const sourceLanguage = page.path.match(/\.(en|jp|ko|zh)\.mdx?$/)?.[1] ?? 'zh';
  const metadata = {
    id: slug.join('/') || 'index',
    title: page.data.title,
    description: page.data.description ?? '',
    version: versionId,
    language: lang,
    sourceLanguage,
    translationFallback: sourceLanguage !== lang,
    audience: page.data.audience ?? (slug[0] === 'admin' ? 'admin' : 'user'),
    category: page.data.category ?? slug.slice(0, 2).join('/'),
    keywords: page.data.keywords ?? [],
    related: (page.data.related ?? []).map(link),
    url: pageUrl,
    markdown: markdownUrl(page, lang),
    sourcePath,
    sourceUrl: `https://github.com/raids-lab/crater/blob/main/${sourcePath}`,
    softwareRef: version.ref,
    softwareCommit: version.commit ?? null,
    initialDocsCommit: version.docsCommit ?? version.commit ?? null,
    chartVersion: chartVersionFor(version),
    contentRevision: `sha256:${createHash('sha256').update(body).digest('hex')}`,
    visibility: 'public',
  };
  // JSON values are valid YAML scalars, including titles with punctuation.
  const frontmatter = Object.entries(metadata).map(([key, value]) => `${key}: ${JSON.stringify(value)}`).join('\n');
  return { metadata, markdown: `---\n${frontmatter}\n---\n\n${body}` };
}
