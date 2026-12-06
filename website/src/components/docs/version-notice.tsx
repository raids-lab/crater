'use client';

import { useSearchParams } from 'next/navigation';
import { useTranslations } from 'next-intl';
import { Callout } from 'fumadocs-ui/components/callout';

export function MissingVersionPageNotice() {
  const params = useSearchParams();
  const t = useTranslations('DocsVersion');
  if (!params.has('missing-page')) return null;
  return <Callout type="info">{t('missingPage')}</Callout>;
}
