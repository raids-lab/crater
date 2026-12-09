'use client';

import { useMemo } from 'react';
import Link from 'next/link';
import { usePathname } from 'next/navigation';
import { useTranslations } from 'next-intl';
import { DocsLayout, type DocsLayoutProps } from 'fumadocs-ui/layouts/docs';
import { getLayoutTabs } from 'fumadocs-ui/layouts/shared';
import { flattenTree } from 'fumadocs-core/page-tree';
import { defaultDocsVersion, docsHref, versionFromPath } from '@/lib/docs-version';
import { missingPageHref } from '@/lib/docs-routing.mjs';

function EmptyOverviewTree() {
  return null;
}

export function VersionLayout({ lang, ...props }: DocsLayoutProps & { lang: string }) {
  const pathname = usePathname();
  const t = useTranslations('DocsVersion');
  const links = useTranslations('Links');
  const version = versionFromPath(pathname);
  const section = pathname.split(`/docs/${version}/`)[1]?.split('/')[0];
  const isSection = section === 'user' || section === 'admin';
  const tabs = useMemo(() => getLayoutTabs(props.tree, {
    transform(tab, folder) {
      if (folder.root !== 'version') return null;
      const targetVersion = versionFromPath(tab.url);
      const slug = pathname.split(`/docs/${version}`)[1] ?? '/';
      const target = docsHref(lang, targetVersion, slug);
      const pages = [...flattenTree(folder.children), ...(folder.index ? [folder.index] : [])];
      const exists = pages.some((page) => page.url.replace(/\/$/, '') === target.replace(/\/$/, ''));
      return {
        ...tab,
        title: targetVersion,
        description: t(targetVersion === 'latest' ? 'development' : targetVersion === defaultDocsVersion ? 'stable' : 'archived'),
        // Keep the native root dropdown, and make a missing-page fallback explicit.
        props: { href: exists ? target : missingPageHref(tab.url, slug.replace(/^\/+|\/+$/g, '')) },
      };
    },
  }), [props.tree, pathname, lang, version, t]);

  return (
    <DocsLayout
      {...props}
      tabs={tabs}
      links={[]}
      sidebar={{
        ...props.sidebar,
        defaultOpenLevel: 0,
        banner: (
          <nav className="docs-section-switch" aria-label={`${links('userGuide')} / ${links('adminGuide')}`}>
            {(['user', 'admin'] as const).map((id) => (
              <Link
                key={id}
                href={docsHref(lang, version, id)}
                aria-current={section === id ? 'page' : undefined}
              >
                {links(id === 'user' ? 'userGuide' : 'adminGuide')}
              </Link>
            ))}
          </nav>
        ),
        // The version overview already offers both sections through the switch.
        components: isSection ? props.sidebar?.components : {
          Item: EmptyOverviewTree,
          Folder: EmptyOverviewTree,
          Separator: EmptyOverviewTree,
        },
      }}
    />
  );
}
