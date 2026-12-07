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

import { docs } from "@/.source";
import { i18n } from "@/lib/i18n";
import { loader } from "fumadocs-core/source";
import { icons } from "lucide-react";
import { createElement } from "react";
import { posix } from 'node:path';

// See https://fumadocs.vercel.app/docs/headless/source-api for more info
export const source = loader({
  i18n,
  // it assigns a URL to your pages
  baseUrl: "/docs",
  icon(icon) {
    if (icon && icon in icons)
      return createElement(icons[icon as keyof typeof icons]);
  },
  source: docs.toFumadocsSource(),
});

/** Resolve authored page paths, including legacy .md links to renamed .mdx files. */
export function resolvePageHref(href: string, page: ReturnType<typeof source.getPages>[number]): string {
  const native = source.resolveHref(href, page);
  if (native !== href || !/^\.\.?\//.test(href)) return native;
  const [path] = href.split(/[?#]/, 1);
  const slug = posix.join(posix.dirname(page.path), decodeURI(path))
    .replace(/(?:\.(?:en|zh|jp|ko))?\.mdx?$/, '')
    .replace(/(?:^|\/)index$/, '');
  const target = source.getPage(slug.split('/').filter(Boolean), page.locale);
  return target ? href.replace(/^[^?#]*/, target.url) : href;
}
