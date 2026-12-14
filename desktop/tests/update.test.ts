import assert from 'node:assert/strict'
import { test } from 'node:test'
import { buildMirrorUrl, compareReleaseVersion, isSafeReleaseUrl, normalizeMirrorUrl, parseSha256Sums,
  pickPlatformAsset } from '../shared/update.ts'

test('镜像地址支持前缀、端口和原样保留的模板，空白表示直连', () => {
  assert.equal(normalizeMirrorUrl(''), '')
  assert.equal(normalizeMirrorUrl(' \t\n'), '')
  assert.equal(normalizeMirrorUrl(' https://gh-proxy.com '), 'https://gh-proxy.com/')
  assert.equal(normalizeMirrorUrl('http://localhost:7890/p/'), 'http://localhost:7890/p/')
  const target = 'https://github.com/owner/repo/releases/download/v1.2.3/test.zip'
  assert.equal(buildMirrorUrl(target, ' '), target)
  assert.equal(buildMirrorUrl(target, 'https://gh-proxy.com'), 'https://gh-proxy.com/' + target)
  for (const template of ['https://mirror.test/{url}', 'https://mirror.test/get?file={url}&a=1']) {
    assert.equal(normalizeMirrorUrl(template), template)
    assert.equal(buildMirrorUrl(target, template), template.replace('{url}', target))
  }
})

test('镜像地址拒绝非法协议、无效主机、凭据和控制字符', () => {
  for (const raw of ['ftp://gh.example', 'file:///etc', '//mirror.test', 'http://', 'http:///path', 'https://bad host',
    'http://localhost:99999/', 'https://{url}/', 'http://user@example.com', 'https://:pass@example.com',
    'http://user:pass@example.com/{url}', 'https://abc\r.example', 'http://a\nb', 'https://a/\0b',
    'https://a/\u007f', 'https://a/\n', 'https://good.example\\@evil.test']) {
    assert.throws(() => normalizeMirrorUrl(raw), /镜像地址/)
    assert.throws(() => buildMirrorUrl('https://github.com', raw), /镜像地址/)
  }
})

test('相同标签、基础版本回退和 SemVer 排序，包括数字、字母及构建元数据', () => {
  const compare = (from: string, to: string) => compareReleaseVersion(from, '1.0.0', to, to.includes('-'))
  assert.equal(compare(' main-20261214-c278fc7 ', 'main-20261214-c278fc7'), 0)
  assert.equal(compare('v2.3.4', 'v2.3.4'), 0)
  assert.equal(compare('', 'v1.0.0'), 0)
  assert.equal(compare('', 'v1.0.1'), 1)
  assert.equal(compare('1.2.3', 'v1.2.3+sha'), 0)
  assert.equal(compare('1.2.3', 'unknown'), 0)
  const ordered = ['v1.2.3', '1.2.4-1', 'v1.2.4-alpha', 'v1.2.4-beta.1', '1.2.4-beta.10', '1.2.4-rc',
    '1.2.4', '1.2.10', 'v1.10.0', 'v2.0.0']
  for (let index = 1; index < ordered.length; index++) {
    assert.equal(compare(ordered[index - 1], ordered[index]), 1)
    assert.equal(compare(ordered[index], ordered[index - 1]), -1)
  }
  assert.equal(compare('v1.2.4-beta.1', 'v1.2.4'), 1)
  assert.equal(compare('v1.2.4', 'v1.2.4-beta.1'), -1)
})

test('预览构建按日期比较，同日不同提交可更新，切回正式版要求基础版本升高', () => {
  const current = 'main-20261214-c278fc7'
  const compare = (tag: string) => compareReleaseVersion(current, '1.0.0', tag, tag.startsWith('main-'))
  assert.equal(compare('main-20261213-ffffff0'), -1)
  assert.equal(compare('main-20261214-0000000'), 1)
  assert.equal(compare('main-20261215-0000000'), 1)
  assert.equal(compare('v1.0.0'), 0)
  assert.equal(compare('v0.9.0'), -1)
  assert.equal(compare('v1.1.0'), 1)
  assert.equal(compareReleaseVersion('v1.0.0', '1.0.0', current, true), 1)
  assert.equal(compareReleaseVersion('v1.0.0', '1.0.0', current, false), 0)
})

test('严格匹配三端安装包、Windows 两种回退及同一发布的校验文件', () => {
  const [mac, setup, zip, image, deb, sums] = ['Vibe-Light-macOS-arm64.zip', 'Vibe-Light-Windows-x64-Setup.exe',
    'Vibe-Light-Windows-x64-portable.zip', 'Vibe-Light-Linux-x64.AppImage', 'Vibe-Light-Linux-x64.deb',
    'SHA256SUMS.txt'].map(name => ({ name, size: 5, browser_download_url: 'https://github.com/' + name }))
  const all = [mac, setup, zip, image, deb, sums]
  const select = (platform: NodeJS.Platform, arch: string, installed = false, appImage = false, assets = all) =>
    pickPlatformAsset(assets, platform, arch, { isAppImage: appImage, isWindowsInstalled: installed })
  assert.deepEqual(select('darwin', 'arm64'), { asset: mac, sums })
  assert.deepEqual(select('win32', 'x64', true), { asset: setup, sums })
  assert.deepEqual(select('win32', 'x64'), { asset: zip, sums })
  assert.equal(select('win32', 'x64', true, false, [zip]).asset, zip)
  assert.equal(select('win32', 'x64', false, false, [setup]).asset, setup)
  assert.deepEqual(select('linux', 'x64', false, true), { asset: image, sums })
  assert.deepEqual(select('linux', 'x64'), { asset: deb, sums })
  assert.equal(select('linux', 'x64', false, false, [image]).asset, undefined)
  assert.equal(select('linux', 'x64', false, false, [deb]).sums, undefined)
  assert.equal(select('darwin', 'x64').asset, undefined)
  assert.equal(select('win32', 'arm64').asset, undefined)
})

test('校验清单支持两种标记、相对路径与空格，过滤无效哈希、空行和注释', () => {
  const hash = 'aE25'.repeat(16)
  const result = parseSha256Sums(['# 清单', '', '  # 说明', hash + '  ./a.zip', hash + ' *release/file b.deb',
    hash + '  .\\folder\\c.exe', hash.slice(1) + '  short', hash + 'a  long', 'G'.repeat(64) + '  invalid',
    hash, hash + 'no-space', '   '].join('\r\n'))
  assert.deepEqual([...result], ['a.zip', 'file b.deb', 'c.exe'].map(name => [name, hash.toLowerCase()]))
})

test('只能打开本仓库在 GitHub 的 HTTPS 发布页及其子路径', () => {
  const repo = 'owner/project', page = 'https://github.com/' + repo + '/releases'
  for (const url of [page, page + '/', page + '/tag/v2.0.0', page + '/latest', page + '?page=2']) {
    assert.ok(isSafeReleaseUrl(url, repo))
  }
  for (const url of ['file:///tmp/archive', 'http://github.com/owner/project/releases', page + '-fake',
    page + '/../../other', page + '/%2e%2e/settings', page + '/a\\b', page + '/a\n',
    page.replace('owner', 'other'), page.replace('github.com', 'github.com.evil.test'),
    page.replace('github.com', 'user:pass@github.com'), page.replace('github.com', 'github.com:9000'),
    page.replace('github.com', 'github.com@evil.test'), page.replace('/releases', '/issues')]) {
    assert.equal(isSafeReleaseUrl(url, repo), false, url)
  }
  assert.equal(isSafeReleaseUrl(page, '../project'), false)
})
