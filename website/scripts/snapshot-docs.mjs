// Copyright 2026 The Crater Project Team, RAIDS-Lab
// Usage: node website/scripts/snapshot-docs.mjs vX.Y.Z [--docs-ref <commit-or-ref>].
import { execFileSync } from 'node:child_process';
import {
  existsSync, lstatSync, mkdirSync, mkdtempSync, readFileSync, readdirSync,
  realpathSync, renameSync, rmSync, writeFileSync,
} from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';

const websiteRoot = fileURLToPath(new URL('../', import.meta.url));
const releasePattern = /^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/;
const json = (value) => `${JSON.stringify(value, null, 2)}\n`;

export function readVersionsManifest(directory, pendingVersion) {
  const manifest = JSON.parse(readFileSync(join(directory, 'docs-versions.json'), 'utf8'));
  if (!Array.isArray(manifest.versions) || !releasePattern.test(manifest.defaultVersion)) {
    throw new Error('docs-versions.json requires versions and a formal defaultVersion.');
  }
  const ids = new Set();
  for (const version of manifest.versions) {
    if (ids.has(version.id)) throw new Error(`Duplicate version: ${version.id}`);
    ids.add(version.id);
    if (version.id === 'latest') {
      if (version.ref !== 'main') throw new Error('latest must use ref main.');
    } else if (!releasePattern.test(version.id) || version.ref !== version.id
      || !/^[a-f0-9]{40}$/.test(version.commit)
      || typeof version.docsRef !== 'string' || !version.docsRef
      || !/^[a-f0-9]{40}$/.test(version.docsCommit)
      || version.chartVersion !== version.id.slice(1)
      || version.appVersion !== version.chartVersion) {
      throw new Error(`Invalid release provenance: ${version.id}`);
    }
  }
  if (manifest.versions.at(-1)?.id !== 'latest') throw new Error('latest must be the last version.');
  if (!ids.has(manifest.defaultVersion) && manifest.defaultVersion !== pendingVersion) {
    throw new Error(`defaultVersion is not listed: ${manifest.defaultVersion}`);
  }
  return manifest;
}

function chartField(chart, field) {
  const match = chart.match(new RegExp(`^${field}:[ \\t]*["']?(\\d+\\.\\d+\\.\\d+)["']?[ \\t]*(?:#.*)?$`, 'm'));
  if (!match) throw new Error(`Chart.yaml has no valid ${field}.`);
  return match[1];
}

function setVersionMetadata(directory, version) {
  for (const section of ['', 'user', 'admin']) {
    const root = join(directory, section);
    const files = readdirSync(root).filter((name) => /^meta(?:\.[^.]+)?\.json$/.test(name));
    if (!files.includes('meta.json')) throw new Error(`The source documentation has no ${section || 'version'} meta.json.`);
    for (const name of files) {
      const filename = join(root, name);
      const meta = JSON.parse(readFileSync(filename, 'utf8'));
      if (section) {
        // Section roots let Fumadocs show only the current section's chapters.
        meta.pages = ['index', ...meta.pages.filter((page) => page !== 'index')];
        meta.root = true;
      } else {
        meta.pages = meta.pages.filter((page) => !page.startsWith('---'));
        meta.root = 'version';
        meta.title = version;
      }
      writeFileSync(filename, json(meta));
    }
  }
}

export function snapshotDocs(tag, directory = websiteRoot, docsRef = tag) {
  if (!releasePattern.test(tag)) throw new Error('Expected a formal tag vX.Y.Z.');
  const manifest = readVersionsManifest(directory, tag);
  if (manifest.versions.some(({ id }) => id === tag)) {
    throw new Error(`Refusing to overwrite listed snapshot ${tag}.`);
  }
  const docsDestination = join(directory, 'content/docs', tag);
  const assetsDestination = join(directory, 'public/docs-assets', tag);
  for (const destination of [docsDestination, assetsDestination]) {
    if (lstatSync(destination, { throwIfNoEntry: false })) {
      throw new Error(`Refusing to overwrite existing snapshot: ${destination}`);
    }
  }

  const git = (...args) => execFileSync('git', args, {
    cwd: dirname(directory), maxBuffer: 64 * 1024 * 1024,
  });
  const commit = git('rev-parse', '--verify', `refs/tags/${tag}^{commit}`).toString().trim();
  const chart = git('show', `${commit}:charts/crater/Chart.yaml`).toString();
  const chartVersion = chartField(chart, 'version');
  const appVersion = chartField(chart, 'appVersion');
  if (chartVersion !== tag.slice(1) || appVersion !== tag.slice(1)) {
    throw new Error(`${tag} does not match Chart.yaml version=${chartVersion}, appVersion=${appVersion}.`);
  }

  const docsCommit = docsRef === tag ? commit
    : git('rev-parse', '--verify', '--end-of-options', `${docsRef}^{commit}`).toString().trim();
  const entries = git('ls-tree', '-rz', docsCommit, '--', 'website/content/docs', 'website/public')
    .toString().split('\0').filter(Boolean).map((line) => {
      const [header, filename] = line.split('\t');
      const [mode, type, object] = header.split(' ');
      if (type !== 'blob' || !['100644', '100755'].includes(mode)) {
        throw new Error(`Unsupported snapshot entry: ${filename} (${mode}).`);
      }
      return { filename, object, mode };
    });
  // Versioned source trees keep the continuously maintained docs under latest.
  const docsPrefix = entries.some(({ filename }) => filename === 'website/content/docs/latest/meta.json')
    ? 'website/content/docs/latest/' : 'website/content/docs/';
  const docs = entries.filter(({ filename }) => filename.startsWith(docsPrefix));
  const assets = entries.filter(({ filename }) => filename.startsWith('website/public/')
    && !filename.startsWith('website/public/docs-assets/'));
  if (docs.length === 0) throw new Error(`${docsRef} contains no documentation.`);

  const staging = mkdtempSync(join(directory, '.docs-snapshot-'));
  try {
    for (const [files, prefix, target] of [
      [docs, docsPrefix, 'docs'], [assets, 'website/public/', 'assets'],
    ]) {
      mkdirSync(join(staging, target));
      for (const entry of files) {
        const destination = join(staging, target, entry.filename.slice(prefix.length));
        mkdirSync(dirname(destination), { recursive: true });
        writeFileSync(destination, git('cat-file', 'blob', entry.object), {
          flag: 'wx', mode: Number.parseInt(entry.mode, 8) & 0o777,
        });
      }
    }
    setVersionMetadata(join(staging, 'docs'), tag);
    manifest.versions.splice(-1, 0, { id: tag, ref: tag, commit, docsRef, docsCommit, chartVersion, appVersion });
    const metaPath = join(directory, 'content/docs/meta.json');
    const rootMeta = JSON.parse(readFileSync(metaPath, 'utf8'));
    delete rootMeta.root;
    rootMeta.pages = manifest.versions.map(({ id }) => id);
    writeFileSync(join(staging, 'manifest.json'), json(manifest));
    writeFileSync(join(staging, 'meta.json'), json(rootMeta));
    mkdirSync(dirname(assetsDestination), { recursive: true });
    renameSync(join(staging, 'docs'), docsDestination);
    renameSync(join(staging, 'assets'), assetsDestination);
    renameSync(join(staging, 'manifest.json'), join(directory, 'docs-versions.json'));
    renameSync(join(staging, 'meta.json'), metaPath);
  } finally {
    rmSync(staging, { recursive: true, force: true });
  }
  return { tag, commit, docsRef, docsCommit, chartVersion, appVersion, docsFiles: docs.length, assetFiles: assets.length };
}

if (
  process.argv[1]
  && existsSync(resolve(process.argv[1]))
  && realpathSync(resolve(process.argv[1])) === realpathSync(fileURLToPath(import.meta.url))
) {
  const { values, positionals } = parseArgs({
    allowPositionals: true,
    options: { 'docs-ref': { type: 'string' } },
  });
  if (positionals.length !== 1) throw new Error('Usage: node scripts/snapshot-docs.mjs vX.Y.Z [--docs-ref <commit-or-ref>]');
  console.log(JSON.stringify(snapshotDocs(positionals[0], websiteRoot, values['docs-ref']), null, 2));
}
