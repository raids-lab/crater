// Copyright 2026 The Crater Project Team, RAIDS-Lab
import i18n from 'i18next'
import assert from 'node:assert/strict'
import test from 'node:test'

import {
  imageImportLinkSchema,
  imageLinkSchema,
  parseImageLink,
} from '../src/components/image/image-link.ts'

await i18n.init({ lng: 'cimode' })

test('image links retain the registry address and extract the final name and tag', () => {
  for (const link of [
    'crater.buaa.edu.cn:8002/team/train:v1',
    'crater.buaa.edu.cn/team/train:v1',
    'crater.buaa.edu.cn/team/sub/train:v1',
    'localhost:1/train:v1',
    '127.0.0.1:65535/team/sub/train:v1',
  ]) {
    const imageLink = imageLinkSchema.parse(link)
    assert.equal(imageImportLinkSchema.parse(link), link)
    assert.equal(imageLink, link)
    assert.deepEqual(parseImageLink(imageLink), { imageName: 'train', imageTag: 'v1' })
  }
})

test('Harbor imports accept a digest with a registry port and validate both parts', () => {
  const digest = 'sha256:' + 'a'.repeat(64)
  const link = 'registry:8002/team/sub/train@' + digest
  assert.equal(imageImportLinkSchema.parse(link), link)
  assert.equal(imageLinkSchema.safeParse(link).success, false)
  assert.equal(imageImportLinkSchema.safeParse(link.slice(0, -1)).success, false)
  assert.equal(imageImportLinkSchema.safeParse('registry/team/train:v1@' + digest).success, false)
  const result = imageImportLinkSchema.safeParse('registry:65536/team/train@' + digest)
  assert.equal(result.success, false)
  assert.equal(result.error.issues[0].message, 'imageLink.invalidPort')
})

test('invalid registry ports get a port-specific error', () => {
  for (const port of ['', 'abc', '-1', '1.5', '0', '65536', '80:02']) {
    const result = imageLinkSchema.safeParse('registry:' + port + '/team/train:v1')
    assert.equal(result.success, false, port)
    assert.equal(result.error.issues[0].message, 'imageLink.invalidPort')
  }
})

test('a registry port cannot replace a tag or introduce extra separators', () => {
  for (const link of [
    'registry:8002/team/train',
    'registry:8002/team/train:',
    'registry:8002/team/train:v1:extra',
    'registry:8002/team//train:v1',
  ]) {
    const result = imageLinkSchema.safeParse(link)
    assert.equal(result.success, false, link)
    assert.equal(result.error.issues[0].message, 'imageLink.invalidFormat')
  }
})
