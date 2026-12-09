// Copyright 2026 The Crater Project Team, RAIDS-Lab

/**
 * Select the entry point independently of the public site's stable release label.
 * @param {{ defaultVersion: string, versions: { id: string }[] }} manifest
 * @param {Record<string, string | undefined>} env
 */
export function docsBuildContext(manifest, env = process.env) {
  const embedded = env.CRATER_DOCS_EMBEDDED === 'true';
  if (!embedded) return { embedded, entryVersion: manifest.defaultVersion };
  const appVersion = env.CRATER_DOCS_APP_VERSION;
  const buildType = env.CRATER_DOCS_BUILD_TYPE;
  if (!appVersion || !['release', 'development'].includes(buildType ?? '')) {
    throw new Error('Embedded docs require CRATER_DOCS_APP_VERSION and CRATER_DOCS_BUILD_TYPE (release or development).');
  }
  if (buildType === 'release' && !/^\d+\.\d+\.\d+$/.test(appVersion)) {
    throw new Error('Embedded release docs require an X.Y.Z application version.');
  }
  const requestedVersion = buildType === 'release' ? `v${appVersion}` : 'latest';
  const missingSnapshot = !manifest.versions.some(({ id }) => id === requestedVersion);
  const entryVersion = missingSnapshot ? 'latest' : requestedVersion;
  if (!manifest.versions.some(({ id }) => id === entryVersion)) {
    throw new Error(`Missing embedded documentation source: ${entryVersion}`);
  }
  return { embedded, appVersion, buildType, requestedVersion, entryVersion, missingSnapshot };
}

/** Pin repository source references while keeping other repositories and explicit refs intact. */
export function versionedSourceHref(href, ref) {
  return href.replace(
    /^(https:\/\/(?:github\.com\/raids-lab\/crater\/(?:blob|tree)|raw\.githubusercontent\.com\/raids-lab\/crater)\/)main(?=\/|[?#]|$)/,
    `$1${ref}`,
  );
}

/** A shared query contract for static redirects and the client-side version menu. */
export function missingPageHref(root, requestedPath) {
  return `${root}?missing-page=${encodeURIComponent(requestedPath)}`;
}
