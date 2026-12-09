// Copyright 2026 The Crater Project Team, RAIDS-Lab
// Run after pnpm build. These assertions check the actual static export.
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import test from 'node:test';
import { unified } from 'unified';
import remarkParse from 'remark-parse';
import remarkGfm from 'remark-gfm';

const root = fileURLToPath(new URL('../', import.meta.url));
const out = join(root, 'out');
const manifest = JSON.parse(readFileSync(join(root, 'docs-versions.json'), 'utf8'));
const read = (path) => readFileSync(join(out, path.replace(/^\/crater\//, '')), 'utf8');
const parser = unified().use(remarkParse).use(remarkGfm);

test('each version/locale index describes usable Markdown and HTML from the same public source', () => {
  const rootIndex = read('llms.txt');
  let count = 0;
  for (const { id } of manifest.versions) for (const lang of ['zh', 'en', 'jp', 'ko']) {
    const indexUrl = `/crater/llms/${lang}/${id}/index.json`;
    assert.ok(rootIndex.includes(indexUrl), indexUrl);
    const index = JSON.parse(read(indexUrl));
    assert.equal(index.version, id);
    assert.equal(index.language, lang);
    assert.ok(index.documents.length > 0);
    assert.equal(new Set(index.documents.map((doc) => doc.id)).size, index.documents.length);
    for (const doc of index.documents) {
      count++;
      assert.equal(doc.visibility, 'public');
      assert.equal(doc.version, id);
      assert.equal(doc.language, lang);
      assert.equal(doc.translationFallback, doc.sourceLanguage !== lang);
      assert.match(doc.contentRevision, /^sha256:[a-f0-9]{64}$/);
      assert.ok(existsSync(join(dirname(root), doc.sourcePath)), doc.sourcePath);
      const html = read(`${doc.url}index.html`);
      assert.ok(html.includes(`version:${id}`), doc.url);
      const text = read(doc.markdown);
      assert.ok(text.includes(`# ${doc.title}\n`));
      const body = text.replace(/^---\n[\s\S]*?\n---\n/, '');
      assert.doesNotMatch(body, /<(?:Cards?|Callout|ChartBadge|CraterChartVersionNotice|Mermaid)\b|<chart-version>/);
      const tree = parser.parse(body);
      const visit = (node) => {
        if (node.type === 'image' && node.url.startsWith('/crater/')) {
          const filename = decodeURIComponent(new URL(node.url, 'https://example.com').pathname.slice('/crater/'.length));
          assert.ok(existsSync(join(out, filename)), `${doc.markdown}: ${node.url}`);
        }
        if (node.type === 'link' && /^\/crater\/(en|zh|jp|ko)\/docs\//.test(node.url)) {
          const target = new URL(node.url, 'https://example.com');
          assert.ok(existsSync(join(out, decodeURIComponent(target.pathname.slice('/crater/'.length)), 'index.html')), `${doc.markdown}: ${node.url}`);
        }
        node.children?.forEach(visit);
      };
      visit(tree);
    }
  }
  assert.ok(count >= 680, `Expected all product pages, received ${count}`);
});

test('historical links, Chart components, commands, tables, callouts and diagrams survive export', () => {
  for (const version of ['v1.4.4', 'v1.4.5']) {
    const chart = read(`llms/zh/${version}/admin/chart.md`);
    assert.ok(chart.includes(`https://github.com/raids-lab/crater/tree/${version}/charts/crater`));
    assert.ok(chart.includes(`Chart ${version.slice(1)}`));
    const tables = parser.parse(chart).children.filter((node) => node.type === 'table');
    const portRow = tables.flatMap((table) => table.children).find((row) =>
      row.children[0].children.some((node) => node.value === 'backendConfig.port'),
    );
    assert.ok(portRow, `${version}: Chart parameter table preserved`);
    assert.ok(portRow.children.some((cell) =>
      cell.children.some((node) => node.value?.includes(':8088')),
    ), `${version}: Chart port default preserved`);
    const quickStart = read(`llms/en/${version}/admin/quick-start.md`);
    assert.ok(quickStart.includes(`--version ${version.slice(1)}`));
    assert.match(quickStart, /```(?:bash|sh)/);
  }
  const overview = read('llms/zh/latest/index.md');
  assert.match(overview, /\/crater\/zh\/docs\/latest\/user\/?\)/);
  const account = read('llms/zh/latest/user/quick-start/user-account.md');
  assert.match(account, /```mermaid/);
  const fallback = JSON.parse(read('llms/en/latest/index.json')).documents.find((doc) => doc.id === 'admin/more/scheduler-extender');
  assert.equal(fallback.sourceLanguage, 'zh');
  assert.equal(fallback.translationFallback, true);
});
