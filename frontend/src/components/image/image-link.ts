// Copyright 2026 The Crater Project Team, RAIDS-Lab
import i18n from 'i18next'
import { z } from 'zod'

// Capture the registry port separately so malformed ports get a specific error.
const imageLinkPattern = /^[a-zA-Z0-9.-]+(?::([^/]*))?(?:\/[\w.-]+)+([:@].+)$/
const tagPattern = /^:\w(?:[\w.-]*\w)?$/
const importReferencePattern = /^(?::\w[\w.-]{0,127}|@sha256:[a-f0-9]{64})$/

function validateImageLink(value: string, ctx: z.RefinementCtx, referencePattern: RegExp) {
  const match = imageLinkPattern.exec(value)
  if (!match || !referencePattern.test(match[2])) {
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

export const imageLinkSchema = z.string().superRefine((value, ctx) => {
  validateImageLink(value, ctx, tagPattern)
})

export const imageImportLinkSchema = z
  .string()
  .max(512, { message: '镜像链接不能超过 512 个字符' })
  .superRefine((value, ctx) => validateImageLink(value, ctx, importReferencePattern))

export function parseImageLink(imageLink: string) {
  const parts = imageLink.slice(imageLink.lastIndexOf('/') + 1).split(':')
  if (parts.length !== 2) return { imageName: '', imageTag: '' }
  return { imageName: parts[0], imageTag: parts[1] }
}
