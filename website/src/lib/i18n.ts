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
import type { I18nConfig } from "fumadocs-core/i18n";
import type { Translations } from 'fumadocs-ui/i18n';
import { locales, defaultLocale } from '@/i18n/config';

export const i18n: I18nConfig = {
  defaultLanguage: defaultLocale,
  languages: [...locales],
};

// Fumadocs 16 uses English message IDs. Keep the existing message catalogs.
export function getUITranslations(messages: Record<string, string>): Partial<Translations> {
  return {
    'Search(search trigger)': messages.search,
    'Search(search dialog)': messages.search,
    'Open Search(search trigger)(aria-label)': messages.search,
    'No results found(search dialog)': messages.searchNoResult,
    'On this page(table of contents)': messages.toc,
    'Table of Contents(inline table of contents)': messages.toc,
    'No Headings(table of contents)': messages.tocNoHeadings,
    'Last updated on(page footer)': messages.lastUpdate,
    'Choose a language(language switcher)': messages.chooseLanguage,
    'Next Page(pagination)': messages.nextPage,
    'Previous Page(pagination)': messages.previousPage,
    'Edit on GitHub(edit page)': messages.editOnGithub,
  };
}
