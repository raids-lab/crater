// Copyright 2026 The Crater Project Team, RAIDS-Lab
// Run after Pagefind: node website/scripts/write-doc-redirects.mjs.
import {
  existsSync, mkdirSync, readFileSync, readdirSync, realpathSync, writeFileSync,
} from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { readVersionsManifest } from './snapshot-docs.mjs';
import { docsBuildContext, missingPageHref } from '../src/lib/docs-routing.mjs';

const websiteRoot = fileURLToPath(new URL('../', import.meta.url));
const marker = '<!-- crater-doc-redirect -->';
const languages = { zh: '继续阅读文档', en: 'Continue to documentation', jp: 'ドキュメントへ進む', ko: '문서로 이동' };
const htmlLanguages = { zh: 'zh-CN', en: 'en', jp: 'ja', ko: 'ko' };
const escapeHtml = (value) => value.replace(/[&<>"']/g, (char) => ({
  '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
})[char]);

function redirectHtml(language, canonical, missingPage) {
  const target = missingPage ? missingPageHref(canonical, missingPage) : canonical;
  const scriptTarget = JSON.stringify(target).replaceAll('<', '\\u003c');
  return `<!doctype html>
${marker}
<html lang="${htmlLanguages[language]}" data-pagefind-ignore>
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<link rel="canonical" href="${escapeHtml(canonical)}">
<meta http-equiv="refresh" content="0;url=${escapeHtml(target)}">
<title>${languages[language]}</title>
</head>
<body data-pagefind-ignore>
<p><a id="destination" href="${escapeHtml(target)}">${languages[language]}</a></p>
<script>
const target = new URL(${scriptTarget}, window.location.origin);
const fallbackQuery = target.search.slice(1);
target.search = window.location.search;
if (fallbackQuery) target.search += (target.search ? '&' : '?') + fallbackQuery;
target.hash = window.location.hash;
document.getElementById('destination').href = target.href;
window.location.replace(target.href);
</script>
</body>
</html>
`;
}

function routeSlugs(directory, prefix = '') {
  const slugs = [];
  for (const entry of readdirSync(directory, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      slugs.push(...routeSlugs(join(directory, entry.name), `${prefix}${entry.name}/`));
    } else if (entry.name === 'index.html') {
      slugs.push(prefix.slice(0, -1));
    }
  }
  return slugs;
}

export function writeDocRedirects(directory = websiteRoot, env = process.env) {
  const manifest = readVersionsManifest(directory);
  const { entryVersion } = docsBuildContext(manifest, env);
  const out = join(directory, 'out');
  const versionIds = new Set(manifest.versions.map(({ id }) => id));
  const outputLanguages = readdirSync(out, { withFileTypes: true })
    .filter((entry) => entry.isDirectory() && Object.hasOwn(languages, entry.name))
    .map((entry) => entry.name);
  if (!outputLanguages.includes('zh')) throw new Error('The exported Chinese documentation is missing.');

  const redirects = [];
  for (const language of outputLanguages) {
    const docs = join(out, language, 'docs');
    const root = `/crater/${language}/docs/${entryVersion}/`;
    const defaultRoot = join(docs, entryVersion);
    if (!existsSync(join(defaultRoot, 'index.html'))) {
      throw new Error(`Missing default documentation homepage: ${language}/${entryVersion}`);
    }
    const slugs = new Set();
    for (const { id } of manifest.versions) {
      const versionRoot = join(docs, id);
      if (!existsSync(join(versionRoot, 'index.html'))) {
        throw new Error(`Missing exported documentation version: ${language}/${id}`);
      }
      for (const slug of routeSlugs(versionRoot)) slugs.add(slug);
    }
    for (const slug of slugs) {
      // A historic slug must never claim an actual version's namespace.
      if (versionIds.has(slug.split('/')[0])) continue;
      const destinationExists = existsSync(join(defaultRoot, slug, 'index.html'));
      const canonical = destinationExists && slug
        ? root + slug.split('/').map(encodeURIComponent).join('/') + '/' : root;
      redirects.push({
        filename: join(docs, slug, 'index.html'), language, canonical,
        missingPage: destinationExists ? undefined : slug,
      });
    }
  }
  redirects.push({ filename: join(out, 'index.html'), language: 'zh',
    canonical: `/crater/zh/docs/${entryVersion}/` });

  // Check every collision before writing anything; reruns may replace only our pages.
  for (const { filename } of redirects) {
    if (existsSync(filename) && !readFileSync(filename, 'utf8').includes(marker)) {
      throw new Error(`Refusing to overwrite an existing exported page: ${filename}`);
    }
  }
  for (const { filename, language, canonical, missingPage } of redirects) {
    mkdirSync(dirname(filename), { recursive: true });
    writeFileSync(filename, redirectHtml(language, canonical, missingPage));
  }
  return { redirects: redirects.length, languages: outputLanguages, defaultVersion: entryVersion };
}

if (
  process.argv[1]
  && existsSync(resolve(process.argv[1]))
  && realpathSync(resolve(process.argv[1])) === realpathSync(fileURLToPath(import.meta.url))
) {
  if (process.argv.length !== 2) throw new Error('Usage: node scripts/write-doc-redirects.mjs');
  console.log(JSON.stringify(writeDocRedirects(), null, 2));
}
