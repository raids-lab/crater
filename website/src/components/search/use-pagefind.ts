'use client';

import { useEffect, useState } from 'react';
import type { SortedResult } from 'fumadocs-core/search';

interface PagefindSearchResult {
  results: {
    id: string;
    data: () => Promise<PagefindResultData>;
  }[];
}

interface PagefindResultData {
  url: string;
  excerpt: string;
  meta: {
    title: string;
  };
  sub_results?: {
    title: string;
    url: string;
    excerpt: string;
  }[];
}

interface PagefindOptions {
  lang: string;
  version: string;
}

interface PagefindInstance {
  init: () => Promise<void>;
  search: (term: string, options: { filters: Record<string, string> }) => Promise<PagefindSearchResult>;
}

// Each instance retains its language index when another language is opened.
const instances = new Map<string, PagefindInstance>();

export function usePagefindSearch(search: string, { lang, version }: PagefindOptions) {
  const key = JSON.stringify([lang, version, search]);
  const [query, setQuery] = useState<{
    key?: string;
    isLoading: boolean;
    data: SortedResult[] | 'empty' | undefined;
    error?: Error;
  }>({ isLoading: false, data: undefined });

  useEffect(() => {
    if (!search) return;
    let active = true;
    const timer = setTimeout(async () => {
      setQuery({ key, data: undefined, isLoading: true });

      try {
        const basePath = '/crater'; 
        const pagefindModule = await import(/* webpackIgnore: true */ /* turbopackIgnore: true */ `${basePath}/pagefind/pagefind.js`);
        if (!active) return;
        let pagefind = instances.get(lang);
        if (!pagefind) {
          pagefind = pagefindModule.createInstance({
            ranking: { termFrequency: 0.5, pageLength: 0.75 },
            excerptLength: 30,
          }) as PagefindInstance;
          instances.set(lang, pagefind);
        }
        await pagefind.init();
        if (!active) return;
        const searchResult = await pagefind.search(search, { filters: { lang, version } });
        if (!active) return;

        if (searchResult.results.length === 0) {
          setQuery({ key, isLoading: false, data: 'empty' });
          return;
        }

        const pages = await Promise.all(
          searchResult.results.slice(0, 5).map((r) => r.data())
        );

        const formatted: SortedResult[] = [];
        
        pages.forEach((page, pageIndex) => {
          let pageUrl = page.url.replace(basePath, '');
          if (!pageUrl.startsWith('/')) pageUrl = '/' + pageUrl;

          formatted.push({
            id: `pg-${pageIndex}`,
            url: pageUrl,
            type: 'page',
            content: page.meta.title || 'Untitled',
          });

          if (!page.sub_results || page.sub_results.length === 0) {
            formatted.push({
              id: `link-${pageIndex}`,
              url: pageUrl,
              type: 'text',
              content: page.excerpt,
            });
            return;
          }

          let lastSectionTitle = '';
          
          page.sub_results.forEach((sub, subIndex) => {
            let subUrl = sub.url.replace(basePath, '');
            if (!subUrl.startsWith('/')) subUrl = '/' + subUrl;

            if (sub.title !== lastSectionTitle && sub.title !== page.meta.title) {
               lastSectionTitle = sub.title;
               formatted.push({
                 id: `head-${pageIndex}-${subIndex}`,
                 url: subUrl, 
                 type: 'heading',
                 content: sub.title,
               });
            }

            formatted.push({
              id: `sub-${pageIndex}-${subIndex}`,
              url: subUrl,
              type: 'text',
              content: sub.excerpt,
            });
          });
        });

        if (active) setQuery({ key, isLoading: false, data: formatted });
      } catch (e) {
        if (active) setQuery({ key, isLoading: false, data: undefined, error: e instanceof Error ? e : new Error(String(e)) });
      }
    }, 200);

    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [search, lang, version, key]);

  return search && query.key === key ? query : { isLoading: !!search, data: undefined, error: undefined };
}
