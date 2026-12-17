import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import { once } from 'node:events'
import { mkdir, mkdtemp, readFile, readdir, rm, stat, symlink, writeFile } from 'node:fs/promises'
import { createServer, request } from 'node:http'
import type { Server, ServerResponse } from 'node:http'
import { join } from 'node:path'
import { duplexPair } from 'node:stream'
import { test } from 'node:test'
import type { TestContext } from 'node:test'
import { Updater } from '../electron/updater.ts'
import type { UpdaterOptions } from '../electron/updater.ts'
import type { HttpRequest } from '../electron/update-http.ts'
import type { UpdateSettingsInput, UpdateState } from '../shared/types.ts'

const repo = 'owner/test-repo'
const api = 'https://api.github.com/repos/' + repo + '/releases?per_page=15'
const mirror = 'https://mirror.test/'
const name = 'Vibe-Light-Linux-x64.deb'
const setup = 'Vibe-Light-Windows-x64-Setup.exe'
const base = 'https://github.com/' + repo + '/releases/download/v1.2.0/'
const data = Buffer.from('已发布的程序内容'.repeat(4096))
const hash = createHash('sha256').update(data).digest('hex')
const sums = 'SHA256SUMS.txt'

function release(tag = 'v1.2.0', prerelease = false, day = 12, asset = name) {
  return {
    tag_name: tag, name: '版本 ' + tag, draft: false, prerelease, body: '更新说明',
    html_url: 'https://github.com/' + repo + '/releases/tag/' + tag,
    published_at: '2026-12-' + day + 'T10:00:00Z',
    assets: [asset, sums].map(file => ({
      name: file, size: data.length, browser_download_url: 'https://github.com/' + repo + '/releases/download/' + tag + '/' + file,
    })),
  }
}

async function localTransport(t: TestContext, server: Server): Promise<HttpRequest> {
  try {
    server.listen(0, '127.0.0.1')
    await once(server, 'listening')
    const address = server.address()
    assert.ok(address && typeof address !== 'string')
    t.after(() => { server.closeAllConnections(); server.close() })
    return (url, options) => request('http://127.0.0.1:' + address.port + '/' + url.href, { ...options, agent: false })
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== 'EPERM') throw error
    // 沙箱禁止监听时，仍使用 Node 的 HTTP 客户端和服务端解析完整报文，只替换底层套接字。
    return (url, options) => request('http://localhost/' + url.href, { ...options, createConnection: () => {
      const [client, remote] = duplexPair()
      server.emit('connection', remote)
      t.after(() => { client.destroy(); remote.destroy() })
      return Object.assign(client, { setTimeout: () => client })
    } })
  }
}

async function fixture(t: TestContext, options: Partial<UpdaterOptions> = {}) {
  const work = join(process.cwd(), '.work')
  await mkdir(work, { recursive: true })
  const root = await mkdtemp(join(work, 'update-'))
  const downloadDir = join(root, '下载 $目录')
  const logs: string[] = [], requests: string[] = [], states: UpdateState[] = [], revealed: string[] = []
  const settings: UpdateSettingsInput = { updateSource: 'github', updateMirrorUrl: mirror, includePrerelease: false }
  const releases = [release()]
  const responses = new Map<string, { status?: number; location?: string; body?: Buffer | string;
    stream?: (res: ServerResponse) => void }>()
  const headers: { accept?: string; agent?: string }[] = []
  const server = createServer((req, res) => {
    const url = req.url!.slice(1)
    requests.push(url)
    headers.push({ accept: req.headers.accept, agent: req.headers['user-agent'] })
    const override = responses.get(url)
    if (override) {
      res.writeHead(override.status ?? 200, override.location ? { Location: override.location } : {})
      if (override.stream) return override.stream(res)
      res.end(override.body ?? '')
      return
    }
    if (url === api || url === mirror + api) return res.end(JSON.stringify(releases))
    if (url.endsWith('/' + sums)) return res.end(hash.toUpperCase() + ' *./' + name + '\n')
    if (!url.endsWith('/' + name)) { res.writeHead(404); res.end(); return }
    res.setHeader('Content-Length', data.length)
    res.write(data.subarray(0, 4096))
    setImmediate(() => res.end(data.subarray(4096)))
  })
  const transport = await localTransport(t, server)
  const updater = new Updater({ repo, version: '1.0.0', platform: 'linux', arch: 'x64', env: {}, downloadDir,
    request: transport, getSettings: () => settings, log: line => logs.push(line),
    onChange: state => states.push({ ...state }), reveal: path => revealed.push(path), ...options })
  t.after(async () => { await updater.dispose(); await rm(root, { recursive: true, force: true }) })
  return { updater, settings, logs, states, releases, responses, headers, requests, revealed, root, downloadDir }
}

test('按平台和版本选择发布，过滤草稿与预览版，使用指定的 API 请求头', async t => {
  const { updater, releases, settings, requests, headers } = await fixture(t)
  releases.unshift({ ...release('v9.0.0'), draft: true }, release('v8.0.0', false, 14, 'other.zip'),
    release('v2.0.0-beta.1', true, 13), release('v1.1.1', false, 13))
  await updater.checkForUpdates()
  assert.deepEqual(requests, [api])
  assert.deepEqual(headers[0], { accept: 'application/vnd.github+json', agent: 'Vibe-Light/1.0.0' })
  const { state } = updater
  assert.equal(state.phase, 'available')
  assert.equal(state.currentTag, 'v1.0.0')
  assert.equal(state.latestTag, 'v1.2.0')
  assert.equal(state.releaseNotes, '更新说明')
  assert.equal(state.latestName, '版本 v1.2.0')
  assert.equal(state.publishedAt, releases.at(-1)?.published_at)
  assert.equal(state.releaseUrl, releases.at(-1)?.html_url)
  assert.equal(state.assetName, name)
  assert.equal(state.assetSize, data.length)
  assert.equal(state.installAction, 'manual')
  assert.ok(state.checkedAt > 0)
  settings.includePrerelease = true
  await updater.checkForUpdates()
  assert.equal(state.latestTag, 'v2.0.0-beta.1')
  releases.splice(0, releases.length, release('v1.0.0'), release('v0.8.0'))
  await updater.checkForUpdates()
  assert.equal(state.phase, 'up-to-date')
  assert.equal(state.latestTag, '')
  assert.equal(state.assetName, '')
})

test('同日多个预览构建以发布时间为准，安装最新提交后不反复升级', async t => {
  const currentTag = 'main-20261214-c278fc7'
  const { updater, settings, releases } = await fixture(t, { currentTag })
  settings.includePrerelease = true
  releases.unshift(release('main-20261214-fffffff', true, 13), release(currentTag, true, 14))
  await updater.checkForUpdates()
  assert.equal(updater.state.phase, 'up-to-date')
  releases[0].published_at = '2026-12-14T18:00:00Z'
  await updater.checkForUpdates()
  assert.equal(updater.state.latestTag, 'main-20261214-fffffff')
})

test('镜像优先下载安装包，直连校验，进度推送且重复下载合并', async t => {
  const { updater, settings, states, requests, downloadDir, revealed } = await fixture(t)
  settings.updateSource = 'mirror'
  await updater.checkForUpdates()
  await Promise.all([updater.downloadUpdate(), updater.downloadUpdate()])
  assert.deepEqual(requests, [api, mirror + base + name, base + sums])
  assert.ok(states.some(s => s.phase === 'downloading' && s.usedMirror && s.totalBytes === data.length &&
    s.downloadedBytes > 0 && s.speedBytesPerSec > 0))
  assert.equal(states.at(-2)?.phase, 'verifying')
  assert.equal(updater.state.phase, 'ready')
  assert.equal(updater.state.usedMirror, true)
  assert.deepEqual(await readdir(downloadDir), [name])
  assert.deepEqual(await readFile(updater.state.downloadedPath), data)
  const escaped = join(downloadDir, name).replaceAll('\\', '\\\\').replace('$', '\\$')
  assert.equal(await updater.updateCommand(), 'sudo apt install "' + escaped + '"')
  await updater.installUpdate()
  assert.deepEqual(revealed, [join(downloadDir, name)])
  assert.equal(updater.state.phase, 'ready')
})

for (const tampered of [false, true]) {
  test(tampered ? '镜像文件被篡改，校验失败后删除并直连重试' : '镜像下载失败后回退 GitHub 直连且只重试一次', async t => {
    const { updater, settings, responses, requests, downloadDir, states, logs } = await fixture(t)
    settings.updateSource = 'mirror'
    responses.set(mirror + base + name, tampered ? { body: Buffer.alloc(data.length, 1) } : { status: 503 })
    await updater.checkForUpdates()
    await updater.downloadUpdate()
    assert.deepEqual(requests, [api, mirror + base + name, ...(tampered ? [base + sums] : []), base + name, base + sums])
    assert.ok(states.some(s => s.phase === 'downloading' && !s.usedMirror && s.downloadedBytes === 0))
    assert.equal(states.filter(s => s.phase === 'verifying').length, tampered ? 2 : 1)
    assert.ok(logs.some(line => line.includes('回退到 GitHub')))
    assert.equal(updater.state.phase, 'ready')
    assert.equal(updater.state.usedMirror, false)
    assert.deepEqual(await readFile(updater.state.downloadedPath), data)
    assert.deepEqual(await readdir(downloadDir), [name])
  })
}

test('直连文件校验不一致，拦截安装且删除临时文件', async t => {
  const { updater, requests, responses, downloadDir, revealed } = await fixture(t)
  responses.set(base + name, { body: '篡改后的文件' })
  await updater.checkForUpdates()
  await assert.rejects(updater.downloadUpdate(), /SHA-256/)
  assert.deepEqual(requests, [api, base + name, base + sums])
  assert.equal(updater.state.phase, 'error')
  assert.equal(updater.state.downloadedPath, '')
  assert.match(updater.state.error, /SHA-256/)
  assert.deepEqual(await readdir(downloadDir), [])
  await assert.rejects(updater.revealUpdateFile(), /已校验/)
  await assert.rejects(updater.installUpdate(), /已校验/)
  assert.deepEqual(revealed, [])
})

test('校验附件缺失、目标哈希缺失、错误的校验值都必须阻止就位', async t => {
  const { updater, releases, responses, downloadDir } = await fixture(t)
  releases[0].assets.pop()
  await updater.checkForUpdates()
  await assert.rejects(updater.downloadUpdate(), /缺少 SHA256SUMS/)
  assert.deepEqual(await readdir(downloadDir), [])
  releases[0] = release()
  for (const body of [hash + '  other.zip', 'invalid  ' + name]) {
    responses.set(base + sums, { body })
    await updater.checkForUpdates()
    await assert.rejects(updater.downloadUpdate(), /有效校验值/)
    assert.deepEqual(await readdir(downloadDir), [])
  }
})

test('API 和校验文件直连失败时回退到镜像，忽略发布数据中的站外下载地址', async t => {
  const { updater, settings, requests, releases, responses } = await fixture(t)
  settings.updateSource = 'mirror'
  responses.set(api, { status: 403 })
  responses.set(base + sums, { status: 502 })
  releases[0].html_url = 'https://evil.test'
  for (const asset of releases[0].assets) asset.browser_download_url = 'http://localhost:1234/file'
  await updater.checkForUpdates()
  assert.equal(updater.state.releaseUrl, 'https://github.com/' + repo + '/releases/tag/v1.2.0')
  await updater.downloadUpdate()
  assert.deepEqual(requests, [api, mirror + api, mirror + base + name, base + sums, mirror + base + sums])
  assert.equal(updater.state.phase, 'ready')
})

test('静默检查失败仅记日志，手动检查展示错误，镜像地址为空时不重试', async t => {
  const { updater, settings, requests, responses, logs } = await fixture(t)
  settings.updateSource = 'mirror'
  settings.updateMirrorUrl = ''
  responses.set(api, { status: 500 })
  await updater.checkForUpdates({ silent: true })
  assert.equal(updater.state.phase, 'idle')
  assert.equal(updater.state.error, '')
  assert.match(logs.join(''), /HTTP 500/)
  await assert.rejects(updater.checkForUpdates(), /检查更新失败/)
  assert.equal(updater.state.phase, 'error')
  assert.match(updater.state.error, /HTTP 500/)
  assert.deepEqual(requests, [api, api])
})

test('允许相对重定向，拒绝非 HTTP 协议并限制最多五跳', async t => {
  const { updater, responses, requests } = await fixture(t)
  responses.set(api, { status: 302, location: '/redirect' })
  responses.set('https://api.github.com/redirect', { body: '[]' })
  await updater.checkForUpdates()
  assert.equal(updater.state.phase, 'up-to-date')
  responses.set(api, { status: 302, location: 'file:///etc/passwd' })
  await assert.rejects(updater.checkForUpdates(), /协议无效/)
  requests.length = 0
  responses.set(api, { status: 307, location: api })
  await assert.rejects(updater.checkForUpdates(), /重定向次数/)
  assert.equal(requests.length, 6)
})

test('仅可定位更新目录内的已校验文件，拒绝丢失、路径改写与符号链接', async t => {
  const { updater, root, revealed } = await fixture(t)
  await updater.checkForUpdates()
  await updater.downloadUpdate()
  const file = updater.state.downloadedPath, outside = join(root, 'outside.deb')
  await writeFile(outside, data)
  updater.state.downloadedPath = outside
  await assert.rejects(updater.revealUpdateFile())
  updater.state.downloadedPath = file
  await rm(file)
  await assert.rejects(updater.revealUpdateFile())
  if (process.platform !== 'win32') {
    await symlink(outside, file)
    await assert.rejects(updater.revealUpdateFile())
  }
  assert.deepEqual(revealed, [])
})

async function downloadAsset(context: Awaited<ReturnType<typeof fixture>>, asset: string) {
  const { updater, releases, responses } = context
  releases[0] = release('v1.2.0', false, 12, asset)
  responses.set(base + asset, { body: data })
  responses.set(base + sums, { body: hash + '  ' + asset })
  await updater.checkForUpdates()
  await updater.downloadUpdate()
  assert.equal(updater.state.phase, 'ready')
}

test('Windows 安装版在准备完成后直接启动静默更新，确认启动后才退出', async t => {
  const order: string[] = []
  const context = await fixture(t, { platform: 'win32', isWindowsInstalled: true,
    beforeInstall: async () => {
      await Promise.resolve()
      order.push('准备完成')
    },
    launch: async (command, args, env, options) => {
      order.push('启动安装程序')
      assert.equal(command, join(context.downloadDir, setup))
      assert.deepEqual(args, ['--updated', '/S', '--force-run'])
      assert.deepEqual(env, {})
      assert.deepEqual(options, { cwd: context.downloadDir, windowsHide: false })
      assert.ok(context.logs.some(line => line.includes(setup)))
      await new Promise<void>(resolve => setImmediate(resolve))
      order.push('启动成功')
    },
    quit: () => order.push('开始退出'),
  })
  await downloadAsset(context, setup)
  assert.equal(context.updater.state.installAction, 'auto')
  await context.updater.installUpdate()
  assert.equal(context.updater.state.phase, 'installing')
  assert.deepEqual(order, ['准备完成', '启动安装程序', '启动成功', '开始退出'])
})

for (const reason of ['', '系统策略禁止打开此文件']) {
  test(reason ? 'Windows 系统回退失败时保留应用并展示安装错误' : 'Windows 直接启动失败后由系统打开安装向导再退出', async t => {
    const order: string[] = []
    const context = await fixture(t, { platform: 'win32', isWindowsInstalled: true,
      launch: async () => {
        order.push('直接启动')
        throw Object.assign(new Error('拒绝访问'), { code: 'EACCES' })
      },
      openPath: async file => {
        assert.match(context.logs.join(''), /直接启动.*EACCES/)
        order.push(file)
        return reason
      },
      quit: () => order.push('退出'),
    })
    await downloadAsset(context, setup)
    const { updater, logs } = context
    const file = updater.state.downloadedPath
    if (reason) {
      await assert.rejects(updater.installUpdate(), /系统策略禁止/)
      assert.equal(updater.state.phase, 'error')
      assert.match(updater.state.error, /无法通过系统打开安装程序/)
      assert.deepEqual(order, ['直接启动', file])
    } else {
      await updater.installUpdate()
      assert.equal(updater.state.phase, 'installing')
      assert.match(logs.join(''), /回退.*安装向导/)
      assert.deepEqual(order, ['直接启动', file, '退出'])
    }
  })
}

test('Windows 无系统回退时保留权限提示，诊断日志隐藏路径和凭据', async t => {
  const context = await fixture(t, { platform: 'win32', isWindowsInstalled: true,
    launch: async path => {
      const message = 'spawn ' + path + ' token=private-token https://download.test/?sig=private-signature'
      throw Object.assign(new Error(message), { code: 'EPERM', path })
    },
    quit: assert.fail,
  })
  await downloadAsset(context, setup)
  await assert.rejects(context.updater.installUpdate(), /访问权限/)
  assert.equal(context.updater.state.error, '安装更新失败。请检查文件和目录的访问权限。')
  assert.ok(context.logs.some(line => /诊断.*EPERM.*spawn/.test(line)))
  assert.doesNotMatch(context.logs.join(''), /下载 \$目录|private-token|private-signature/)
})

test('Windows 便携版只定位文件，不执行安装前准备', async t => {
  const portable = await fixture(t, { platform: 'win32', isWindowsInstalled: false,
    beforeInstall: async () => assert.fail(), quit: assert.fail })
  await downloadAsset(portable, 'Vibe-Light-Windows-x64-portable.zip')
  assert.equal(portable.updater.state.installAction, 'manual')
  await portable.updater.installUpdate()
  assert.deepEqual(portable.revealed, [portable.updater.state.downloadedPath])
})

test('安装前重新计算哈希，不启动已经被替换的可执行文件', async t => {
  const context = await fixture(t, { platform: 'win32', beforeInstall: async () => assert.fail(),
    launch: async () => assert.fail(), quit: assert.fail })
  await downloadAsset(context, setup)
  await writeFile(context.updater.state.downloadedPath, '校验后的修改')
  await assert.rejects(context.updater.installUpdate(), /已被修改/)
  assert.equal(context.updater.state.phase, 'error')
  assert.deepEqual(await readdir(context.downloadDir), [])
})

test('AppImage 安装助手只接收同目录的可执行副本，路径不可用时改为手动安装', async t => {
  const env: NodeJS.ProcessEnv = {}
  let temporary = '', quitting = false
  const context = await fixture(t, { env, launch: async (command, args) => {
    assert.equal(command, '/bin/sh')
    assert.match(args[1], /mv -f/)
    assert.ok(!args[1].includes(env.APPIMAGE!))
    assert.equal(args[3], String(process.pid))
    assert.equal(args[4], env.APPIMAGE)
    temporary = args[5]
  }, quit: () => { quitting = true } })
  const image = join(context.root, "旧版 $Vibe 'Light'.AppImage")
  env.APPIMAGE = image
  await writeFile(image, '旧版')
  await downloadAsset(context, 'Vibe-Light-Linux-x64.AppImage')
  assert.equal(context.updater.state.installAction, 'auto')
  await context.updater.installUpdate()
  assert.ok(quitting)
  assert.ok(temporary.startsWith(image + '.update-'))
  assert.deepEqual(await readFile(temporary), data)
  if (process.platform !== 'win32') assert.equal((await stat(temporary)).mode & 0o777, 0o755)
  assert.equal(await readFile(image, 'utf8'), '旧版')
  const manual = await fixture(t, { env: { APPIMAGE: join(context.root, 'missing.AppImage') } })
  await downloadAsset(manual, 'Vibe-Light-Linux-x64.AppImage')
  assert.equal(manual.updater.state.installAction, 'manual')
  assert.match(manual.updater.state.manualHint, /AppImage/)
})

test('macOS 在应用包外手动安装，包内解压检查、清理属性、签名后交给助手', async t => {
  const asset = 'Vibe-Light-macOS-arm64.zip'
  const manual = await fixture(t, { platform: 'darwin', arch: 'arm64', execPath: '/opt/node' })
  await downloadAsset(manual, asset)
  assert.equal(manual.updater.state.installAction, 'manual')
  const bundle = join(manual.root, 'Vibe Light.app')
  const execPath = join(bundle, 'Contents', 'MacOS', 'Vibe Light')
  await mkdir(join(bundle, 'Contents', 'MacOS'), { recursive: true })
  const commands: string[] = []
  const context = await fixture(t, {
    platform: 'darwin', arch: 'arm64', execPath,
    execute: async (command, args) => {
      commands.push(command)
      if (command === '/usr/bin/ditto') {
        assert.equal(args[0], '-xk')
        const contents = join(args[2], 'Vibe Light.app', 'Contents')
        await mkdir(join(contents, 'MacOS'), { recursive: true })
        await writeFile(join(contents, 'Info.plist'), '')
        await writeFile(join(contents, 'MacOS', 'Vibe Light'), data, { mode: 0o755 })
      } else if (command === '/usr/bin/xattr') assert.equal(args[0], '-cr')
      else assert.deepEqual(args.slice(0, 4), ['--force', '--deep', '--sign', '-'])
    },
    launch: async (command, args) => {
      commands.push(command)
      assert.equal(args[3], String(process.pid))
      assert.equal(args[4], bundle)
      assert.equal(args[5], join(args[7], 'Vibe Light.app'))
      assert.match(args[1], /mv "\$4" "\$2"/)
      assert.match(args[1], /open -n "\$2"/)
    },
    quit: () => commands.push('退出'),
  })
  await downloadAsset(context, asset)
  assert.equal(context.updater.state.installAction, 'auto')
  await context.updater.installUpdate()
  assert.deepEqual(commands, ['/usr/bin/ditto', '/usr/bin/xattr', '/usr/bin/codesign', '/bin/sh', '退出'])
})

test('镜像伪造安装包及清单时，按 API 提供的附件摘要交叉校验', async t => {
  const { updater, releases, responses, settings, downloadDir } = await fixture(t)
  settings.updateSource = 'mirror'
  Object.assign(releases[0].assets[0], { digest: 'sha256:' + hash })
  const tampered = Buffer.from('伪造的数据')
  const forged = createHash('sha256').update(tampered).digest('hex')
  responses.set(mirror + base + name, { body: tampered })
  responses.set(base + sums, { status: 502 })
  responses.set(mirror + base + sums, { body: forged + '  ' + name })
  await updater.checkForUpdates()
  await assert.rejects(updater.downloadUpdate(), /发布信息中的 SHA-256/)
  assert.equal(updater.state.phase, 'error')
  assert.deepEqual(await readdir(downloadDir), [])
})

test('退出时中断未完成的下载，删除临时文件且不再尝试直连', async t => {
  const { updater, responses, requests, settings, downloadDir } = await fixture(t)
  settings.updateSource = 'mirror'
  const started = new Promise<void>(resolve => {
    responses.set(mirror + base + name, { stream: res => { res.write(data.subarray(0, 4096)); resolve() } })
  })
  await updater.checkForUpdates()
  const downloading = updater.downloadUpdate()
  await started
  await new Promise<void>(resolve => setImmediate(resolve))
  await updater.dispose()
  await downloading
  assert.deepEqual(requests, [api, mirror + base + name])
  assert.deepEqual(await readdir(downloadDir), [])
})
