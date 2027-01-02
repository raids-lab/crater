// Copyright 2026 The Crater Project Team, RAIDS-Lab
import i18n from 'i18next'
import { z } from 'zod'

// Capture the registry port separately so malformed ports get a specific error.
const imageLinkPattern = /^[a-zA-Z0-9.-]+(?::([^/]*))?(?:\/[\w.-]+)+:\w(?:[\w.-]*\w)?$/

// Imports also support short names, implicit latest and immutable digest references.
const importPattern =
  /^(?:(?:[a-zA-Z0-9.-]+|\[[a-fA-F0-9:]+\])(?::([^/]*))?\/)?(?:[\w.-]+\/)*[\w.-]+(?::\w[\w.-]*)?(?:@sha256:[a-f0-9]{64})?$/

function validateLink(pattern: RegExp, value: string, ctx: z.RefinementCtx) {
  const match = pattern.exec(value)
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
}

export const imageLinkSchema = z
  .string()
  .superRefine((value, ctx) => validateLink(imageLinkPattern, value, ctx))
export const imageImportSchema = z
  .string()
  .trim()
  .superRefine((value, ctx) => validateLink(importPattern, value, ctx))

export function parseImageLink(imageLink: string) {
  const parts = imageLink.slice(imageLink.lastIndexOf('/') + 1).split(':')
  if (parts.length !== 2) return { imageName: '', imageTag: '' }
  return { imageName: parts[0], imageTag: parts[1] }
}
