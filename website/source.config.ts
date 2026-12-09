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

import { defineDocs, defineConfig } from 'fumadocs-mdx/config';
import type { Nodes, Root } from 'mdast';
import { metaSchema, pageSchema } from 'fumadocs-core/source/schema';
import { z } from 'zod';
import { readFileSync, existsSync } from 'node:fs';
import { relative, resolve } from 'node:path';
import versions from './docs-versions.json';
import { replaceSource } from 'fumadocs-core/mdx-plugins/stringifier';
import type { Transformer } from 'unified';
import { versionedSourceHref } from './src/lib/docs-routing.mjs';

function getChartVersion() {
  const fromEnv = process.env.NEXT_PUBLIC_CRATER_CHART_VERSION;
  if (fromEnv && fromEnv !== '<chart-version>') return fromEnv;
  // source.config.ts runs in the website directory
  const chartPath = resolve(process.cwd(), '../charts/crater/Chart.yaml');
  try {
    if (!existsSync(chartPath)) return '<chart-version>';
    const content = readFileSync(chartPath, 'utf8');
    const match = content.match(/^version:\s*["']?([a-zA-Z0-9\.\-\+]+)/m);
    return match ? match[1].trim() : '<chart-version>';
  } catch {
    return '<chart-version>';
  }
}

const developmentChartVersion = getChartVersion();

// Options: https://fumadocs.vercel.app/docs/mdx/collections#define-docs
export const docs = defineDocs({
  dir: 'content/docs',
  docs: {
    schema: pageSchema.extend({
      audience: z.enum(['user', 'admin']).optional(),
      category: z.string().optional(),
      keywords: z.array(z.string()).optional(),
      related: z.array(z.string()).optional(),
    }),
    postprocess: { includeProcessedMarkdown: { output: 'function', headingIds: false } },
  },
  meta: {
    // Fumadocs 16 requires an explicit index for root folders.
    schema: metaSchema.transform((meta) => ({
      ...meta,
      ...(meta.root && !meta.pages?.includes('index') ? { pagesIndex: 'index' } : {}),
    })),
  },
});

export default defineConfig({
  mdxOptions: {
    remarkPlugins: [
      (): Transformer<Root> => (tree, file) => {
        const versionId = relative(resolve('content/docs'), file.path).split(/[\\/]/)[0];
        const version = versions.versions.find((item) => item.id === versionId);
        const chartVersion = versionId === 'latest'
          ? developmentChartVersion
          : version && 'chartVersion' in version ? version.chartVersion : undefined;
        if (!chartVersion || chartVersion === '<chart-version>') {
          throw new Error(`Missing Chart version for ${file.path}`);
        }
        const traverse = (node: Nodes) => {
          if (node.type === 'code' || node.type === 'inlineCode') {
            if (node.value.includes('<chart-version>')) {
              node.value = node.value.replaceAll('<chart-version>', chartVersion);
              const original = String(file).slice(node.position!.start.offset, node.position!.end.offset);
              replaceSource(file, node, original.replaceAll('<chart-version>', chartVersion), 'markdown');
            }
          }
          // Source references in historical prose follow the software release,
          // including autolink text. The same AST feeds HTML and Markdown.
          if (node.type === 'link' || node.type === 'definition') {
            node.url = versionedSourceHref(node.url, version!.ref);
          }
          if (node.type === 'text') {
            const next = versionedSourceHref(node.value, version!.ref);
            if (next !== node.value) {
              node.value = next;
              replaceSource(file, node, next, 'markdown');
            }
          }
          if ('children' in node) {
            node.children.forEach(traverse);
          }
        };
        traverse(tree);
      },
    ],
  },
});
