import { Banner } from 'fumadocs-ui/components/banner'
import { getTranslations } from 'next-intl/server'
import manifest from '../../docs-versions.json'
import { docsBuildContext } from '@/lib/docs-routing.mjs'

export async function EmbeddedDocsNotice({ lang }: { lang: string }) {
  const context = docsBuildContext(manifest)
  if (!context.embedded) {
    return null
  }

  const t = await getTranslations({
    locale: lang,
    namespace: 'EmbeddedDocsNotice',
  })

  return (
    <Banner
      height="clamp(3rem, calc(10rem - 8vw), 7rem)"
      className="border-b"
    >
      <p>
        {context.missingSnapshot
          ? t('missingSnapshot', { version: context.requestedVersion!, fallback: context.entryVersion })
          : t('buildVersion', { version: context.appVersion!, docs: context.entryVersion })}{' '}
        {t('description')}{' '}
        <a
          href={`https://raids-lab.github.io/crater/${lang}/`}
          target="_blank"
          rel="noopener noreferrer"
          className="underline underline-offset-4"
        >
          {t('viewLatest')} ↗
        </a>
      </p>
    </Banner>
  )
}
