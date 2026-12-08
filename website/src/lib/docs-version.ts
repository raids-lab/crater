import manifest from '../../docs-versions.json';
import { versionedSourceHref } from './docs-routing.mjs';

export interface DocsVersion {
  id: string;
  ref: string;
  commit?: string;
  docsRef?: string;
  docsCommit?: string;
  chartVersion?: string;
  appVersion?: string;
}

export const docsVersions: DocsVersion[] = manifest.versions;
export const defaultDocsVersion = manifest.defaultVersion;
export const entryDocsVersion = process.env.NEXT_PUBLIC_CRATER_DOCS_ENTRY_VERSION ?? defaultDocsVersion;

export function getDocsVersion(id: string): DocsVersion | undefined {
  return docsVersions.find((version) => version.id === id);
}

export function versionFromPath(pathname: string): string {
  const match = pathname.match(/\/docs\/([^/]+)/);
  return match && getDocsVersion(match[1]) ? match[1] : entryDocsVersion;
}

export function docsHref(lang: string, version: string, slug = ''): string {
  return `/${lang}/docs/${version}/${slug.replace(/^\/+|\/+$/g, '')}`.replace(/\/?$/, '/');
}

/** Resolve legacy document links within the version and language being read. */
export function versionedDocHref(href: string, lang: string, version: string): string {
  const path = href.replace(/^\/crater(?=\/)/, '');
  const match = path.match(/^\/(?:en\/|zh\/|jp\/|ko\/)?docs(?:\/([^?#]*))?([?#].*)?$/);
  if (!match) return href;
  const slug = match[1] ?? '';
  const explicitVersion = getDocsVersion(slug.split('/')[0]);
  if (explicitVersion) return path;
  return docsHref(lang, version, slug) + (match[2] ?? '');
}

/** Public assets of a release belong to that release's snapshot. */
export function versionedAssetHref(src: string, version: string): string {
  if (version === 'latest' || !src.startsWith('/') || src.startsWith('//')) return src;
  const path = src.replace(/^\/crater(?=\/)/, '');
  if (path.startsWith('/_next/') || path.startsWith('/docs-assets/')) return src;
  return `/crater/docs-assets/${version}${path}`;
}

/** Link policy shared by rendered MDX and its machine-readable form. */
export function resolveDocHref(href: string, lang: string, version: DocsVersion, resolveHref: (href: string) => string): string {
  const resolved = resolveHref(versionedDocHref(versionedSourceHref(href, version.ref), lang, version.id));
  return /^\/(?:crater\/)?[^?#]+\.(?:webp|png|jpe?g|gif|svg|pdf)(?:[?#]|$)/i.test(resolved)
    ? versionedAssetHref(resolved, version.id)
    : resolved;
}

export function chartVersionFor(version: DocsVersion): string {
  const value = version.id === 'latest'
    ? process.env.NEXT_PUBLIC_CRATER_CHART_VERSION
    : version.chartVersion;
  if (!value || value === '<chart-version>') {
    throw new Error(`Missing Chart version for docs ${version.id}`);
  }
  return value;
}

export function chartSourceUrl(version: DocsVersion): string {
  return `https://github.com/raids-lab/crater/blob/${version.ref}/charts/crater/Chart.yaml`;
}
