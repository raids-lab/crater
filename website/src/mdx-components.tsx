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

import defaultMdxComponents from "fumadocs-ui/mdx";
import { CraterChartVersionNotice } from "@/components/mdx/crater-chart-version-notice";
import { ChartBadge } from "@/components/mdx/chart-badge";
import { Mermaid } from "@/components/mdx/mermaid";
import type { MDXComponents } from "mdx/types";
import { chartSourceUrl, chartVersionFor, versionedAssetHref, versionedDocHref, type DocsVersion } from '@/lib/docs-version';

// use this function to get MDX components, you will need it for rendering MDX
export function getMDXComponents(
  version: DocsVersion,
  lang: string,
  resolveHref: (href: string) => string,
): MDXComponents {
  const chartVersion = chartVersionFor(version);
  function link(href: string | undefined) {
    if (!href) return href;
    const resolved = resolveHref(versionedDocHref(href, lang, version.id));
    return /^\/(?:crater\/)?[^?#]+\.(?:webp|png|jpe?g|gif|svg|pdf)(?:[?#]|$)/i.test(resolved)
      ? versionedAssetHref(resolved, version.id)
      : resolved;
  }
  return {
    ...defaultMdxComponents,
    CraterChartVersionNotice: () => <CraterChartVersionNotice version={chartVersion} sourceUrl={chartSourceUrl(version)} />,
    ChartBadge: () => <ChartBadge version={chartVersion} />,
    Mermaid,
    a: ({ href, ...props }) => <defaultMdxComponents.a {...props} href={link(href)} />,
    Card: ({ href, ...props }) => <defaultMdxComponents.Card {...props} href={link(href)} />,
    img: ({ src, ...props }) => <defaultMdxComponents.img {...props} src={typeof src === 'string' ? versionedAssetHref(src, version.id) : src} />,
  };
}
