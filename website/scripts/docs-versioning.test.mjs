// Copyright 2026 The Crater Project Team, RAIDS-Lab
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import {
  copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync,
  readdirSync, renameSync, rmSync, writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { runInNewContext } from 'node:vm';
import { snapshotDocs } from './snapshot-docs.mjs';
import { writeDocRedirects } from './write-doc-redirects.mjs';
import { docsBuildContext, missingPageHref, versionedSourceHref } from '../src/lib/docs-routing.mjs';

const scripts = dirname(fileURLToPath(import.meta.url));
const json = (value) => `${JSON.stringify(value, null, 2)}\n`;
const readJson = (filename) => JSON.parse(readFileSync(filename, 'utf8'));

function put(filename, contents) {
  mkdirSync(dirname(filename), { recursive: true });
  writeFileSync(filename, contents);
}

function temporaryWebsite(t) {
  const root = mkdtempSync(join(tmpdir(), 'crater-doc-versioning-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const website = join(root, 'website');
  mkdirSync(join(website, 'scripts'), { recursive: true });
  for (const script of ['snapshot-docs.mjs', 'write-doc-redirects.mjs']) {
    copyFileSync(join(scripts, script), join(website, 'scripts', script));
  }
  mkdirSync(join(website, 'src/lib'), { recursive: true });
  copyFileSync(join(scripts, '../src/lib/docs-routing.mjs'), join(website, 'src/lib/docs-routing.mjs'));
  return { root, website };
}

function snapshotFixture(t) {
  const fixture = temporaryWebsite(t);
  const { root, website } = fixture;
  const git = (...args) => execFileSync('git', args, { cwd: root, encoding: 'utf8', stdio: ['pipe', 'pipe', 'pipe'] }).trim();
  const commit = () => {
    git('add', '.');
    git('-c', 'user.name=Docs Test', '-c', 'user.email=docs-test@example.com',
      '-c', 'commit.gpgsign=false', 'commit', '-qm', 'fixture');
    return git('rev-parse', 'HEAD');
  };
  git('init', '-q', '-b', 'main');
  put(join(root, 'charts/crater/Chart.yaml'), 'version: 1.4.5\nappVersion: "1.4.5"\n');
  const body = '---\ntitle: Release\n---\nimport Badge from "@/components/badge";\n![Image](./images/test.bin)\n';
  for (const language of ['', '.en', '.jp', '.ko']) {
    put(join(website, `content/docs/meta${language}.json`), json({ root: true, title: 'Original', pages: ['---Overview---', 'index'] }));
    put(join(website, `content/docs/index${language}.mdx`), body);
    for (const section of ['user', 'admin']) {
      put(join(website, `content/docs/${section}/meta${language}.json`), json({
        root: true, pages: ['index'], icon: section === 'user' ? 'UserRound' : 'UserRoundCog',
      }));
      put(join(website, `content/docs/${section}/index${language}.mdx`), body);
    }
  }
  put(join(website, 'content/docs/images/test.bin'), Buffer.from([0, 1, 2, 255]));
  put(join(website, 'public/zh/hero.webp'), Buffer.from([255, 128, 0, 1]));
  const sha = commit();
  git('tag', 'v1.4.5');
  renameSync(join(website, 'content/docs'), join(website, 'content/current'));
  mkdirSync(join(website, 'content/docs'));
  renameSync(join(website, 'content/current'), join(website, 'content/docs/latest'));
  put(join(website, 'content/docs/meta.json'), json({ pages: ['latest'] }));
  put(join(website, 'docs-versions.json'), json({ defaultVersion: 'v1.4.5', versions: [{ id: 'latest', ref: 'main' }] }));
  put(join(website, 'content/docs/latest/index.mdx'), 'Working tree changes must not enter a release.');
  return { ...fixture, git, commit, sha, body };
}

test('image checks preserve exact snapshot copies while rejecting new non-WebP assets', (t) => {
  const { root, website, git, commit } = snapshotFixture(t);
  const original = join(website, 'content/docs/latest/old.png');
  put(original, 'existing release image');
  commit();
  const copy = join(website, 'content/docs/v1.4.5/old.png');
  mkdirSync(dirname(copy), { recursive: true });
  copyFileSync(original, copy);
  git('add', '.');
  const check = () => execFileSync('sh', [join(scripts, 'check-webp-images.sh')], {
    cwd: root, encoding: 'utf8', stdio: ['pipe', 'pipe', 'pipe'],
  });
  assert.doesNotThrow(check);
  put(join(website, 'content/docs/latest/new.png'), 'new image');
  git('add', '.');
  assert.throws(check, (error) => error.status === 1 && error.stdout.includes('new.png'));
});

test('snapshot CLI reads the exact tag from another cwd, preserving bodies, translations and binary assets', (t) => {
  const { website, sha, body } = snapshotFixture(t);
  const output = JSON.parse(execFileSync(process.execPath,
    [join(website, 'scripts/snapshot-docs.mjs'), 'v1.4.5'], { cwd: tmpdir(), encoding: 'utf8' }));
  assert.deepEqual(output, { tag: 'v1.4.5', commit: sha, docsRef: 'v1.4.5', docsCommit: sha, chartVersion: '1.4.5', appVersion: '1.4.5', docsFiles: 25, assetFiles: 1 });
  for (const language of ['', '.en', '.jp', '.ko']) {
    assert.equal(readFileSync(join(website, `content/docs/v1.4.5/index${language}.mdx`), 'utf8'), body);
    assert.deepEqual(readJson(join(website, `content/docs/v1.4.5/meta${language}.json`)), {
      root: 'version', title: 'v1.4.5', pages: ['index'],
    });
    for (const section of ['user', 'admin']) {
      assert.deepEqual(readJson(join(website, `content/docs/v1.4.5/${section}/meta${language}.json`)), {
        root: true, pages: ['index'], icon: section === 'user' ? 'UserRound' : 'UserRoundCog',
      });
    }
  }
  assert.deepEqual(readFileSync(join(website, 'content/docs/v1.4.5/images/test.bin')), Buffer.from([0, 1, 2, 255]));
  assert.deepEqual(readFileSync(join(website, 'public/docs-assets/v1.4.5/zh/hero.webp')), Buffer.from([255, 128, 0, 1]));
  assert.deepEqual(readJson(join(website, 'content/docs/meta.json')), { pages: ['v1.4.5', 'latest'] });
  assert.deepEqual(readJson(join(website, 'docs-versions.json')), {
    defaultVersion: 'v1.4.5', versions: [
      { id: 'v1.4.5', ref: 'v1.4.5', commit: sha, docsRef: 'v1.4.5', docsCommit: sha, chartVersion: '1.4.5', appVersion: '1.4.5' },
      { id: 'latest', ref: 'main' },
    ],
  });
  assert.throws(() => snapshotDocs('v1.4.5', website), /Refusing to overwrite listed/);
  assert.equal(readFileSync(join(website, 'content/docs/latest/index.mdx'), 'utf8'), 'Working tree changes must not enter a release.');
});

test('snapshot rejects invalid releases, Chart mismatches, unknown defaults and existing assets before writing', (t) => {
  const { website, git } = snapshotFixture(t);
  for (const invalid of ['main', '../v1.4.5', 'v1.4.5-rc.1', 'v01.4.5']) {
    assert.throws(() => snapshotDocs(invalid, website), /formal tag/);
  }
  git('tag', 'v1.4.6');
  const manifestPath = join(website, 'docs-versions.json');
  const manifest = readJson(manifestPath);
  put(manifestPath, json({ ...manifest, defaultVersion: 'v1.4.6' }));
  assert.throws(() => snapshotDocs('v1.4.6', website), /does not match Chart/);
  assert.throws(() => snapshotDocs('v1.4.5', website), /defaultVersion is not listed/);
  put(manifestPath, json(manifest));
  put(join(website, 'public/docs-assets/v1.4.5/keep.txt'), 'existing asset');
  assert.throws(() => snapshotDocs('v1.4.5', website), /Refusing to overwrite existing snapshot/);
  assert.equal(readFileSync(join(website, 'public/docs-assets/v1.4.5/keep.txt'), 'utf8'), 'existing asset');
  assert.equal(existsSync(join(website, 'content/docs/v1.4.5')), false);
  assert.equal(readdirSync(website).some((name) => name.startsWith('.docs-snapshot-')), false);
});

test('future versioned tags snapshot latest and current public assets without nesting releases or changing the default', (t) => {
  const { root, website, git, commit } = snapshotFixture(t);
  snapshotDocs('v1.4.5', website);
  put(join(root, 'charts/crater/Chart.yaml'), 'version: 1.4.6\nappVersion: "1.4.6"\n');
  put(join(website, 'content/docs/latest/index.mdx'), 'Future release body');
  const sha = commit();
  git('-c', 'user.name=Docs Test', '-c', 'user.email=docs-test@example.com',
    '-c', 'tag.gpgsign=false', 'tag', '-a', 'v1.4.6', '-m', 'release', '--', sha);
  const result = snapshotDocs('v1.4.6', website);
  assert.equal(result.commit, sha);
  assert.equal(result.docsFiles, 25);
  assert.equal(result.assetFiles, 1);
  assert.equal(readFileSync(join(website, 'content/docs/v1.4.6/index.mdx'), 'utf8'), 'Future release body');
  assert.equal(existsSync(join(website, 'content/docs/v1.4.6/v1.4.5')), false);
  assert.equal(existsSync(join(website, 'public/docs-assets/v1.4.6/docs-assets')), false);
  assert.equal(readJson(join(website, 'docs-versions.json')).defaultVersion, 'v1.4.5');
  assert.deepEqual(readJson(join(website, 'content/docs/meta.json')).pages, ['v1.4.5', 'v1.4.6', 'latest']);
});

test('post-release docs use the selected commit while Chart metadata stays pinned to the release tag', (t) => {
  const { root, website, git, commit, sha } = snapshotFixture(t);
  put(join(website, 'content/docs/latest/index.mdx'), 'Reviewed post-release documentation');
  put(join(website, 'public/zh/hero.webp'), 'Reviewed screenshot');
  put(join(root, 'charts/crater/Chart.yaml'), 'version: 1.5.0\nappVersion: "1.5.0"\n');
  const docsCommit = commit();
  put(join(website, 'content/docs/latest/index.mdx'), 'Uncommitted next-release work');
  const output = JSON.parse(execFileSync(process.execPath,
    [join(website, 'scripts/snapshot-docs.mjs'), 'v1.4.5', '--docs-ref', docsCommit],
    { cwd: tmpdir(), encoding: 'utf8' }));
  assert.equal(output.commit, sha);
  assert.equal(output.docsCommit, docsCommit);
  assert.equal(output.docsRef, docsCommit);
  assert.equal(output.chartVersion, '1.4.5');
  assert.equal(output.appVersion, '1.4.5');
  assert.equal(readFileSync(join(website, 'content/docs/v1.4.5/index.mdx'), 'utf8'), 'Reviewed post-release documentation');
  assert.equal(readFileSync(join(website, 'public/docs-assets/v1.4.5/zh/hero.webp'), 'utf8'), 'Reviewed screenshot');
  assert.equal(git('rev-parse', 'v1.4.5'), sha);
  assert.equal(readJson(join(website, 'docs-versions.json')).versions[0].docsCommit, docsCommit);
  assert.throws(() => snapshotDocs('v1.4.5', website, docsCommit), /Refusing to overwrite listed/);
});

function redirectFixture(t) {
  const fixture = temporaryWebsite(t);
  const { website } = fixture;
  const manifest = { defaultVersion: 'v1.4.5', versions: [
    ...['v1.4.5', 'v1.4.4'].map((id) => ({
      id, ref: id, commit: 'a'.repeat(40), docsRef: id, docsCommit: 'a'.repeat(40), chartVersion: id.slice(1), appVersion: id.slice(1),
    })), { id: 'latest', ref: 'main' },
  ] };
  put(join(website, 'docs-versions.json'), json(manifest));
  for (const language of ['zh', 'en', 'jp', 'ko']) {
    for (const { id } of manifest.versions) {
      put(join(website, 'out', language, 'docs', id, 'index.html'), `<p>${language} ${id}</p>`);
      put(join(website, 'out', language, 'docs', id, 'guide/index.html'), '<p>Official guide</p>');
    }
    put(join(website, 'out', language, 'docs/v1.4.4/retired/index.html'), '<p>Retired guide</p>');
    put(join(website, 'out', language, 'docs/latest/future/index.html'), '<p>Future guide</p>');
    put(join(website, 'out', language, 'docs/v1.4.5/v1.4.4/index.html'), '<p>Reserved slug</p>');
  }
  put(join(website, 'out/pagefind/index.bin'), 'existing search index');
  return { ...fixture, manifest };
}

function followRedirect(html, search, hash) {
  let replaced;
  const anchor = {};
  runInNewContext(html.match(/<script>([\s\S]*?)<\/script>/)[1], {
    URL, document: { getElementById: () => anchor },
    window: { location: { origin: 'https://raids-lab.github.io', search, hash,
      replace: (value) => { replaced = value; } } },
  });
  assert.equal(anchor.href, replaced);
  return new URL(replaced);
}

test('redirect CLI covers four languages and old/new slug union, preserves query/hash, and leaves routes/index untouched', (t) => {
  const { website } = redirectFixture(t);
  const result = JSON.parse(execFileSync(process.execPath, [join(website, 'scripts/write-doc-redirects.mjs')], {
    cwd: tmpdir(), encoding: 'utf8',
  }));
  assert.equal(result.redirects, 17);
  assert.deepEqual(result.languages.sort(), ['en', 'jp', 'ko', 'zh']);
  for (const language of result.languages) {
    const docs = join(website, 'out', language, 'docs');
    const guide = readFileSync(join(docs, 'guide/index.html'), 'utf8');
    assert.match(guide, /name="robots" content="noindex"/);
    assert.match(guide, /data-pagefind-ignore/);
    assert.match(guide, /http-equiv="refresh"/);
    const target = followRedirect(guide, '?q=a%20b&x=1&x=2', '#a%20b');
    assert.equal(target.pathname, `/crater/${language}/docs/v1.4.5/guide/`);
    assert.equal(target.search, '?q=a%20b&x=1&x=2');
    assert.equal(target.hash, '#a%20b');
    for (const slug of ['retired', 'future']) {
      const fallback = readFileSync(join(docs, slug, 'index.html'), 'utf8');
      assert.match(fallback, new RegExp(`rel="canonical" href="/crater/${language}/docs/v1.4.5/"`));
      const target = followRedirect(fallback, '?q=a%20b&x=1&x=2', '#section');
      assert.equal(target.pathname, `/crater/${language}/docs/v1.4.5/`);
      assert.equal(target.search, `?q=a%20b&x=1&x=2&missing-page=${slug}`);
      assert.equal(target.hash, '#section');
    }
    const homepage = followRedirect(readFileSync(join(docs, 'index.html'), 'utf8'), '?source=old', '#overview');
    assert.equal(homepage.pathname, `/crater/${language}/docs/v1.4.5/`);
    assert.equal(homepage.search, '?source=old');
    assert.equal(homepage.hash, '#overview');
    assert.equal(readFileSync(join(docs, 'v1.4.4/index.html'), 'utf8'), `<p>${language} v1.4.4</p>`);
  }
  const root = followRedirect(readFileSync(join(website, 'out/index.html'), 'utf8'), '?root=1', '#intro');
  assert.equal(root.pathname, '/crater/zh/docs/v1.4.5/');
  assert.equal(root.search, '?root=1');
  assert.equal(root.hash, '#intro');
  assert.equal(readFileSync(join(website, 'out/pagefind/index.bin'), 'utf8'), 'existing search index');
  assert.equal(writeDocRedirects(website).redirects, 17);
});

test('redirects refuse existing pages and missing default/version roots before creating any files', (t) => {
  const { website, manifest } = redirectFixture(t);
  const collision = join(website, 'out/en/docs/guide/index.html');
  put(collision, '<p>Existing official page</p>');
  assert.throws(() => writeDocRedirects(website), /Refusing to overwrite an existing exported page/);
  assert.equal(readFileSync(collision, 'utf8'), '<p>Existing official page</p>');
  assert.equal(existsSync(join(website, 'out/index.html')), false);
  assert.equal(existsSync(join(website, 'out/en/docs/retired/index.html')), false);
  rmSync(collision);
  put(join(website, 'docs-versions.json'), json({ ...manifest, defaultVersion: 'latest' }));
  assert.throws(() => writeDocRedirects(website), /formal defaultVersion/);
  put(join(website, 'docs-versions.json'), json({ ...manifest, defaultVersion: 'v1.4.9' }));
  assert.throws(() => writeDocRedirects(website), /defaultVersion is not listed/);
  put(join(website, 'docs-versions.json'), json(manifest));
  rmSync(join(website, 'out/en/docs/v1.4.5/index.html'));
  assert.throws(() => writeDocRedirects(website), /Missing default documentation homepage/);
  assert.equal(existsSync(join(website, 'out/index.html')), false);
});

test('rerunning redirects after an explicit default change updates only generated pages', (t) => {
  const { website, manifest } = redirectFixture(t);
  writeDocRedirects(website);
  put(join(website, 'docs-versions.json'), json({ ...manifest, defaultVersion: 'v1.4.4' }));
  writeDocRedirects(website);
  const root = followRedirect(readFileSync(join(website, 'out/index.html'), 'utf8'), '', '');
  assert.equal(root.pathname, '/crater/zh/docs/v1.4.4/');
  const retired = followRedirect(readFileSync(join(website, 'out/en/docs/retired/index.html'), 'utf8'), '', '#intro');
  assert.equal(retired.pathname, '/crater/en/docs/v1.4.4/retired/');
  assert.equal(retired.search, '');
  assert.equal(retired.hash, '#intro');
});

test('public, matching release, development and release-before-snapshot builds choose the correct entry', (t) => {
  const { website, manifest } = redirectFixture(t);
  const scenarios = [
    [{}, 'v1.4.5', false],
    [{ CRATER_DOCS_EMBEDDED: 'true', CRATER_DOCS_APP_VERSION: '1.4.4', CRATER_DOCS_BUILD_TYPE: 'release' }, 'v1.4.4', false],
    [{ CRATER_DOCS_EMBEDDED: 'true', CRATER_DOCS_APP_VERSION: '1.4.5+dev.1.gabcdef', CRATER_DOCS_BUILD_TYPE: 'development' }, 'latest', false],
    [{ CRATER_DOCS_EMBEDDED: 'true', CRATER_DOCS_APP_VERSION: '1.4.6', CRATER_DOCS_BUILD_TYPE: 'release' }, 'latest', true],
  ];
  for (const [env, entry, missing] of scenarios) {
    const context = docsBuildContext(manifest, env);
    assert.equal(context.entryVersion, entry);
    assert.equal(context.missingSnapshot ?? false, missing);
    writeDocRedirects(website, env);
    const target = followRedirect(readFileSync(join(website, 'out/en/docs/guide/index.html'), 'utf8'), '?x=a%20b', '#steps');
    assert.equal(target.pathname, `/crater/en/docs/${entry}/guide/`);
    assert.equal(target.search, '?x=a%20b');
    assert.equal(target.hash, '#steps');
  }
  // A later image build with the separately reviewed release snapshot selects it.
  const updated = { ...manifest, versions: [...manifest.versions, { id: 'v1.4.6' }] };
  const env = scenarios[3][0];
  assert.equal(docsBuildContext(updated, env).entryVersion, 'v1.4.6');
  assert.equal(docsBuildContext(updated, env).missingSnapshot, false);
  assert.throws(() => docsBuildContext(manifest, { CRATER_DOCS_EMBEDDED: 'true' }), /require/);
});

test('repository source links pin only main, preserving explicit refs, external repos and query/hash', () => {
  for (const prefix of ['https://github.com/raids-lab/crater/blob/', 'https://github.com/raids-lab/crater/tree/', 'https://raw.githubusercontent.com/raids-lab/crater/']) {
    const suffix = '/charts/crater/values.yaml?raw=1#L10';
    assert.equal(versionedSourceHref(`${prefix}main${suffix}`, 'v1.4.4'), `${prefix}v1.4.4${suffix}`);
    assert.equal(versionedSourceHref(`${prefix}v1.4.5${suffix}`, 'v1.4.4'), `${prefix}v1.4.5${suffix}`);
    assert.equal(versionedSourceHref(`${prefix}main${suffix}`, 'main'), `${prefix}main${suffix}`);
  }
  const external = 'https://github.com/another/crater/blob/main/README.md';
  assert.equal(versionedSourceHref(external, 'v1.4.4'), external);
});

test('missing-page links encode the original path without interpreting markup or query syntax', () => {
  const requested = 'user/<script>alert(1)</script>?x=1&b=2';
  const target = new URL(missingPageHref('/crater/en/docs/v1.4.4/', requested), 'https://example.com');
  assert.equal(target.searchParams.get('missing-page'), requested);
  assert.equal(target.searchParams.size, 1);
});
