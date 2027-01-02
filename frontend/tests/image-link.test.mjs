// Copyright 2026 The Crater Project Team, RAIDS-Lab
import i18n from 'i18next'
import assert from 'node:assert/strict'
import test from 'node:test'

import {
  imageImportSchema,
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
    assert.equal(imageLink, link)
    assert.deepEqual(parseImageLink(imageLink), { imageName: 'train', imageTag: 'v1' })
  }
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

test('imports support digests and short names while checking explicit registry ports', () => {
  const digest = '@sha256:' + 'a'.repeat(64)
  for (const link of [
    'alpine',
    'team/train:v1',
    'registry.lab:5000/team/train' + digest,
    '[fd00::1]:5000/train:v1',
  ]) {
    assert.equal(imageImportSchema.parse(' ' + link + ' '), link)
  }
  for (const port of ['0', '65536', 'abc', '']) {
    const result = imageImportSchema.safeParse('registry.lab:' + port + '/team/train' + digest)
    assert.equal(result.success, false)
    assert.equal(result.error.issues[0].message, 'imageLink.invalidPort')
  }
})
