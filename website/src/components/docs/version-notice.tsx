'use client';

import { useSearchParams } from 'next/navigation';
import { useTranslations } from 'next-intl';
import { Callout } from 'fumadocs-ui/components/callout';

export function MissingVersionPageNotice() {
  const params = useSearchParams();
  const t = useTranslations('DocsVersion');
  const requestedPage = params.get('missing-page');
  if (!requestedPage) return null;
  return <Callout type="info">{t('missingPage')} <code>{requestedPage}</code></Callout>;
}
