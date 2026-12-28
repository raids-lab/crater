// Copyright 2026 The Crater Project Team, RAIDS-Lab
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

const locales = ['zhCN', 'enUS', 'ja', 'ko']
const requiredKeys = [
  'navigation.notificationCenter',
  'notice.bell.title',
  'notice.bell.unread',
  'notice.bell.viewAll',
  'notice.tabs.all',
  'notice.tabs.unread',
  'notice.tabs.platform',
  'notice.tabs.personal',
  'notice.scope.platform',
  'notice.scope.personal',
  'notice.severity.normal',
  'notice.severity.important',
  'notice.severity.urgent',
  'notice.source.admin',
  'notice.source.system',
  'notice.status.active',
  'notice.status.withdrawn',
  'notice.center.title',
  'notice.center.markAllRead',
  'notice.admin.title',
  'notice.admin.tabs.platform',
  'notice.admin.tabs.personal',
  'notice.form.confirmPersonalDescription',
  'notice.form.confirmPersonalRecipient',
  'notice.system.gpuStopped.title',
  'notice.system.gpuStopped.body',
  'gpuAnalysis.dialog.confirmAndStop.publishAnnouncement',
  'gpuAnalysis.dialog.confirmAndStop.jobEndedHint',
  'gpuAnalysis.dialog.confirmAndStop.alreadyStoppedHint',
  'gpuAnalysis.toast.announcementSkipped',
  'gpuAnalysis.toast.announcementNotPublished',
  'gpuAnalysis.dialog.confirmAndStop.defaultAnnouncementTitle',
  'gpuAnalysis.dialog.confirmAndStop.defaultAnnouncementContent',
]

for (const locale of locales) {
  test(`${locale} has the notification keys`, () => {
    const path = new URL(`../src/i18n/locales/${locale}/translation.json`, import.meta.url)
    const messages = JSON.parse(readFileSync(path, 'utf8'))
    for (const key of requiredKeys) {
      assert.equal(typeof messages[key], 'string', `${locale} is missing ${key}`)
      assert.notEqual(messages[key].trim(), '', `${locale} has an empty ${key}`)
    }
    assert.equal(messages['notice.settings.title'], undefined)
    assert.equal(messages['notice.toast.hiddenSession'], undefined)
  })
}

test('system notification templates interpolate the GPU stop parameters', () => {
  for (const locale of locales) {
    const path = new URL(`../src/i18n/locales/${locale}/translation.json`, import.meta.url)
    const messages = JSON.parse(readFileSync(path, 'utf8'))
    for (const parameter of ['jobName', 'gpu', 'nodes']) {
      assert.match(messages['notice.system.gpuStopped.body'], new RegExp(`{{${parameter}}}`))
    }
    assert.doesNotMatch(messages['notice.system.gpuStopped.body'], /{{reason}}/)
  }
})
