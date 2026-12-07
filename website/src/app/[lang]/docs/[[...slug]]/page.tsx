/**
 * Copyright 2025 Crater
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import { source, resolvePageHref } from "@/lib/source";
import {
  DocsPage,
  DocsBody,
  DocsDescription,
  DocsTitle,
} from "fumadocs-ui/page";
import { notFound } from "next/navigation";
import {getMDXComponents} from "@/mdx-components";
import {ArrowUpRightIcon, SquarePenIcon} from "lucide-react";
import {getTranslations, setRequestLocale} from "next-intl/server";
import { Suspense } from 'react';
import Link from 'next/link';
import { defaultDocsVersion, docsHref, getDocsVersion } from '@/lib/docs-version';
import { MissingVersionPageNotice } from '@/components/docs/version-notice';
import { markdownUrl } from '@/lib/docs-export';

const documentActionClassName = "w-fit border flex items-center gap-2 no-underline rounded-md p-2 font-medium text-sm text-fd-secondary-foreground bg-fd-secondary transition-colors hover:text-fd-accent-foreground hover:bg-fd-accent";

export default async function Page(props: {
  params: Promise<{ lang: string; slug?: string[] }>;
}) {
  const params = await props.params;
  setRequestLocale(params.lang);
  const version = getDocsVersion(params.slug?.[0] ?? '');
  const page = source.getPage(params.slug, params.lang);
  if (!page || !version) notFound();

  const t = await getTranslations("Fumadocs");
  const tv = await getTranslations('DocsVersion');
  const MDXContent = page.data.body;
  const latestPage = source.getPage([defaultDocsVersion, ...params.slug!.slice(1)], params.lang);
  const latestPath = latestPage?.url ?? docsHref(params.lang, defaultDocsVersion);
  const latestDocumentUrl = `https://raids-lab.github.io/crater${latestPath}`;

  return (
    <DocsPage
      tableOfContent={{
        style: 'clerk',
        enabled: !page.data.full && page.data.toc.length > 0,
      }}
      toc={page.data.toc}
      full={page.data.full}
    >
      <div data-pagefind-ignore className="mb-4 rounded-lg border bg-fd-secondary/40 px-4 py-3 text-sm">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="font-medium">{version.id} · {tv(version.id === 'latest' ? 'development' : version.id === defaultDocsVersion ? 'stable' : 'archived')}</span>
          {version.id !== defaultDocsVersion && <Link href={latestPath} className="text-fd-primary underline underline-offset-4">{tv('latest')}</Link>}
        </div>
        <p className="mt-1 text-fd-muted-foreground">{version.id === 'latest' ? tv('developmentNotice') : tv('releaseNotice', { version: version.id })}</p>
      </div>
      <Suspense><MissingVersionPageNotice /></Suspense>
      <article lang={params.lang} data-pagefind-body data-pagefind-filter={`version:${version.id}`}>
        <DocsTitle className="text-3xl" data-pagefind-filter={`lang:${params.lang}`}>{page.data.title}</DocsTitle>
        <DocsDescription>{page.data.description}</DocsDescription>
        <DocsBody>
        <MDXContent
          components={getMDXComponents(version, params.lang, (href) => resolvePageHref(href, page))}
        />
        <div data-pagefind-ignore className="mt-2 flex flex-wrap items-center gap-2">
          <a href={markdownUrl(page, params.lang)} className={documentActionClassName}>
            Markdown
          </a>
          <a
            href={`https://github.com/raids-lab/crater/blob/main/website/content/docs/${page.path}`}
            rel="noreferrer noopener"
            target="_blank"
            className={documentActionClassName}
          >
            <SquarePenIcon className="size-4" />
            {t("editOnGithub")}
          </a>
          <a
            href={latestDocumentUrl}
            rel="noreferrer noopener"
            target="_blank"
            className={documentActionClassName}
          >
            <ArrowUpRightIcon className="size-4" />
            {t("viewLatestDocs")}
          </a>
        </div>
        </DocsBody>
      </article>
    </DocsPage>
  );
}

export function generateStaticParams() {
  return source.generateParams();
}

export async function generateMetadata(props: {
  params: Promise<{ lang: string; slug?: string[] }>;
}) {
  const params = await props.params;
  const page = source.getPage(params.slug, params.lang);
  if (!page) notFound();

  return {
    title: page.data.title,
    description: page.data.description,
    alternates: { types: { 'text/markdown': markdownUrl(page, params.lang) } },
  };
}
