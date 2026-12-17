import { test } from 'node:test'
import assert from 'node:assert/strict'
import { linuxAutostartEntry, normalizeRelayUrl, panelBounds, redactLog, sortAgents, stableBinaryPath, trayKey } from '../shared/helpers.ts'
import type { Agent, AgentState } from '../shared/types.ts'

test('规范化地址与 Go 的基址规则一致，可反复规范化', () => {
  const cases = [
    [' \tHTTPS://relay.example/// \n', 'https://relay.example'],
    ['http://localhost:8080/api/v1', 'http://localhost:8080'],
    ['http://127.0.0.1:8080/API/V1/', 'http://127.0.0.1:8080'],
    ['https://relay.example/home-hub/api/v1/', 'https://relay.example/home-hub'],
    ['https://[::1]:8080/home-hub///Api/v1////', 'https://[::1]:8080/home-hub'],
    ['https://RELAY.Example:443/a%2Fb/api/v1', 'https://RELAY.Example:443/a%2Fb'],
    ['https://relay.example/api/v1/other', 'https://relay.example/api/v1/other'],
    ['https://api/v1/', 'https://api/v1'],
    ['https://relay.example/Api/V1/api/v1', 'https://relay.example'],
    ['http://relay/a//b/../c', 'http://relay/a//b/../c'],
    ['https://relay/中 文', 'https://relay/%E4%B8%AD%20%E6%96%87'],
    ['http://[fe80::1%25eth0]/api/v1', 'http://[fe80::1%25eth0]'],
    ['http://[fe80::1%25eth%30]/api/v1', 'http://[fe80::1%25eth0]'],
    ['\u0085http://relay/a\u2028b\u0085', 'http://relay/a%E2%80%A8b'],
    ['https://灯.example/', 'https://%E7%81%AF.example'],
  ]
  for (const [input, expected] of cases) {
    assert.equal(normalizeRelayUrl(input), expected)
    assert.equal(normalizeRelayUrl(expected), expected)
  }
})

test('拒绝无效主机、端口、凭据、查询及片段，错误不回显输入', () => {
  for (const input of ['', ' ', '//relay.example', 'ftp://relay', 'http://', 'http://:80/', 'http:///home',
    'https://@relay', 'https://user:private-value@relay/', 'https://relay/?token=private-value', 'https://relay/?',
    'https://relay/#', 'http://bad host', 'http://a..b', 'http://.invalid', 'https://-bad', 'https://bad-',
    'http://[bad]', 'http://[1.2.3.4]', 'http://999.1.2.3', 'http://001.2.3.4', 'http://relay:',
    'http://relay:0', 'http://relay:65536', 'https://host:private-value', 'https://host/%zzprivate-value',
    'https://h\\ost', 'http://ho\nst', 'http://[::1%25en%0A]', 'http://[::1%25a b]', 'https://' + 'a'.repeat(64) + '.com']) {
    assert.throws(() => normalizeRelayUrl(input), (error: Error) => error.message.includes('API 地址') && !error.message.includes('private-value'))
  }
})

test('三个系统的稳定安装目录均使用无空格的应用子路径', () => {
  for (const platform of ['darwin', 'linux']) {
    const home = platform === 'darwin' ? '/Users/alice' : '/home/alice'
    assert.equal(stableBinaryPath(platform, home + '/'), home + '/.vibe-light/bin/vibe-agent')
    assert.doesNotMatch(stableBinaryPath(platform, home), /\s/)
  }
  const windows = stableBinaryPath('win32', 'C:\\Users\\alice', 'D:\\Local\\')
  assert.equal(windows, 'D:\\Local\\VibeLight\\bin\\vibe-agent.exe')
  assert.doesNotMatch(windows, /\s/)
  assert.equal(stableBinaryPath('win32', 'C:/Users/alice'), 'C:\\Users\\alice\\AppData\\Local\\VibeLight\\bin\\vibe-agent.exe')
  assert.equal(stableBinaryPath('win32', 'C:\\Users\\Kai Li'), 'C:\\Users\\Kai Li\\AppData\\Local\\VibeLight\\bin\\vibe-agent.exe')
})

test('日志清理请求头、JSON、环境变量、引号和查询参数中的令牌', () => {
  const secret = 'one.TEST_token+/='
  const samples = ['Authorization: BeArEr ' + secret, '{"Token":"' + secret + '"}',
    'token=' + secret, 'ACCESS_TOKEN = ' + secret, 'VIBE_TOKEN=' + secret, 'apiKey=' + secret,
    'https://relay/?access_token=' + secret + '&next=page', 'refreshToken: ' + secret, 'auth-token="' + secret + ' with spaces"']
  for (const line of samples) {
    assert.ok(!redactLog(line).includes(secret), line)
    assert.match(redactLog(line), /已脱敏/)
  }
  assert.equal(redactLog('{"token":"line\\" tail","other":true}'), '{"token":"[已脱敏]","other":true}')
  assert.equal(redactLog('复制了 ' + secret, secret), '复制了 [已脱敏]')
  assert.equal(redactLog(redactLog('Bearer one&two token=one&two', 'one&two')), 'Bearer [已脱敏] token=[已脱敏]')
  assert.equal(redactLog('连接延迟 23ms'), '连接延迟 23ms')
  assert.ok(redactLog(samples[6]).endsWith('&next=page'))
})

test('不同代理协议均隐藏完整凭据，保留主机、端口和普通邮箱', () => {
  for (const [scheme, host] of [['http', 'proxy.example.com:8080'], ['https', 'proxy:443'],
    ['socks5', '127.0.0.1:1080'], ['SOCKS5', '[::1]:1080']]) {
    const url = scheme + '://private-user:p%40ss:w@rd@' + host
    const masked = scheme + '://***@' + host
    assert.equal(redactLog(url), masked)
    assert.equal(redactLog(masked), masked)
  }
  const line = '连接 http://alice:secret1@proxy:80，改用 socks5://bob:secret2@localhost:1080\n' +
    '{"agyProxyUrl":"https://eve:secret3@proxy:443","token":"secret4"} 联系 ops@example.com'
  assert.equal(redactLog(line), '连接 http://***@proxy:80，改用 socks5://***@localhost:1080\n' +
    '{"agyProxyUrl":"https://***@proxy:443","token":"[已脱敏]"} 联系 ops@example.com')
  assert.equal(redactLog('https://relay/path/user@example.com'), 'https://relay/path/user@example.com')
  const json = '{"url":"https://example.com","email":"dev@example.com"}'
  assert.equal(redactLog(json), json)
})

test('错误只回显代理凭据片段、原始非法地址或解码后的密码时也能脱敏', () => {
  const proxy = 'https://private-user:p%40ss%3Aword@proxy:8443'
  const text = redactLog(proxy + ' private-user:p@ss:word p%40ss%3Aword device-secret', 'device-secret', proxy)
  assert.doesNotMatch(text, /proxy|private-user|ss:word|ss%3Aword|device-secret/)
  assert.equal(redactLog('地址无效 invalid:raw%zz@bad', '', 'invalid:raw%zz@bad'), '地址无效 [已脱敏]')
  assert.equal(redactLog('token=secret1 Bearer secret2 e:b', '', 'http://e:b@host'),
    'token=[已脱敏] Bearer [已脱敏] [已脱敏]:[已脱敏]')
  assert.equal(redactLog('password=p&ss', '', 'https://user:p%26ss@proxy'), 'password=[已脱敏]')
})

test('暂停和断开优先于任何灯色', () => {
  const pairs = [['waiting_input', 'yellow'], ['running', 'red'], ['idle', 'green'], ['offline', 'gray']] as const
  for (const [state, key] of pairs) {
    assert.equal(trayKey(false, true, state), key)
    assert.equal(trayKey(true, true, state), 'gray')
    assert.equal(trayKey(false, false, state), 'gray')
  }
  assert.equal(trayKey(false, true), 'gray')
})

test('Linux 自启命令保留可执行路径和隐藏参数', () => {
  for (const path of ['/usr/bin/vibe-light', '/home/a/Apps/Vibe-Light.AppImage', '/home/a/应用 程序/Vibe Light.AppImage']) {
    const entry = linuxAutostartEntry(path)
    assert.match(entry, /^\[Desktop Entry\]\nType=Application\n/)
    assert.ok(entry.split('\n').includes('Exec="' + path + '" --hidden'))
    assert.ok(entry.endsWith('\n'))
  }
  assert.ok(linuxAutostartEntry('/bin/electron', ['/home/a/Vibe Light']).includes('Exec="/bin/electron" "/home/a/Vibe Light" --hidden'))
  const entry = linuxAutostartEntry('/tmp/a"$`\\%f')
  assert.ok(entry.includes('Exec="/tmp/a\\\\"\\\\$\\\\`\\\\\\\\%%f" --hidden'))
  assert.throws(() => linuxAutostartEntry('/a\nExec=other'))
})

function agent(id: string, state: AgentState, updatedAt: number): Agent {
  return { sessionId: id, harness: 'codex', project: '', title: '', detail: '', state, updatedAt }
}
test('活跃会话按等待、运行、空闲与更新时间排序，不改动输入', () => {
  const input = [agent('b', 'idle', 9), agent('r1', 'running', 2), agent('w1', 'waiting_input', 1),
    agent('w2', 'waiting_input', 4), agent('r2', 'running', 8), agent('o', 'offline', 10)]
  assert.deepEqual(sortAgents(input).map(item => item.sessionId), ['w2', 'w1', 'r2', 'r1', 'b'])
  assert.equal(input[0].sessionId, 'b')
  assert.deepEqual(sortAgents([]), [])
})

test('面板靠近顶部、底部和侧边托盘，支持负坐标及小屏幕', () => {
  const area = { x: -1280, y: 24, width: 1280, height: 800 }
  assert.deepEqual(panelBounds({ x: -650, y: 0, width: 20, height: 24 }, area),
    { x: -845, y: 30, width: 410, height: 640 })
  assert.deepEqual(panelBounds({ x: -12, y: 826, width: 16, height: 20 }, area),
    { x: -410, y: 180, width: 410, height: 640 })
  assert.equal(panelBounds({ x: -1302, y: 400, width: 20, height: 20 }, area).x, -1276)
  const small = { x: 1200, y: -400, width: 320, height: 390 }
  assert.deepEqual(panelBounds({ x: 1540, y: -460, width: 0, height: 0 }, small), small)
  for (const x of [-1800, -1279, -500, 0, 400]) for (const y of [-300, 0, 410, 799, 1400]) {
    const r = panelBounds({ x, y, width: 18, height: 18 }, area)
    assert.ok(r.x >= area.x && r.y >= area.y && r.x + r.width <= 0 && r.y + r.height <= 824)
  }
})
