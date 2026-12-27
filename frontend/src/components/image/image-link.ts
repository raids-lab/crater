// Copyright 2026 The Crater Project Team, RAIDS-Lab
import i18n from 'i18next'
import { z } from 'zod'

// Capture the registry port separately so malformed ports get a specific error.
const imageLinkPattern = /^[a-zA-Z0-9.-]+(?::([^/]*))?(?:\/[\w.-]+)+:\w(?:[\w.-]*\w)?$/

export const imageLinkSchema = z.string().superRefine((value, ctx) => {
  const match = imageLinkPattern.exec(value)
  if (!match) {
    ctx.addIssue({
      code: 'custom',
      message: i18n.t(value ? 'imageLink.invalidFormat' : 'imageLink.required'),
    })
    return
  }

  const port = match[1]
  if (port !== undefined && (!/^\d+$/.test(port) || Number(port) < 1 || Number(port) > 65535)) {
    ctx.addIssue({ code: 'custom', message: i18n.t('imageLink.invalidPort') })
  }
})

export function parseImageLink(imageLink: string) {
  const parts = imageLink.slice(imageLink.lastIndexOf('/') + 1).split(':')
  if (parts.length !== 2) return { imageName: '', imageTag: '' }
  return { imageName: parts[0], imageTag: parts[1] }
}
