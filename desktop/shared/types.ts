export type AgentState = 'waiting_input' | 'running' | 'idle' | 'offline'
export type TrayKey = 'yellow' | 'red' | 'green' | 'gray'
export type ManagedHarness = 'codex' | 'antigravity' | 'zcode'
export type HookTarget = ManagedHarness | '--all'
export type Harness = ManagedHarness | 'dsh'

export interface Agent {
  sessionId: string
  harness: string
  project: string
  title: string
  state: AgentState
  detail: string
  updatedAt: number
}

export interface Counts { waiting: number; running: number; idle: number }
export interface DeviceSummary {
  deviceId: string
  deviceName: string
  online: boolean
  state: AgentState
  counts: Counts
  updatedAt: number
}
export interface DeviceSnapshot extends DeviceSummary {
  serverTime: number
  agents: Agent[]
}
export interface StatusSnapshot extends DeviceSnapshot {
  lastReportAt: number
  connected: boolean
  lastLatencyMs: number
  lastError: string
  relayUrl: string
}

// Go 使用缺省字段做增量合并，尤其要区分省略 token 和显式传入空字符串。
export interface ConfigPayload {
  relayUrl?: string
  token?: string
  deviceId?: string
  deviceName?: string
  socketPath?: string
  dshSessionsDir?: string
}
export interface ConfigSummary {
  configPath: string
  relayUrl: string
  hasToken: boolean
  deviceId: string
  deviceName: string
  socketPath: string
  dshSessionsDir: string
}
export interface ConnectionResult {
  ok: boolean
  normalizedRelayUrl: string
  endpoint: string
  statusCode: number
  latencyMs: number
  error: string
}
export interface HookCommand { event: string; command: string }
export interface HookInspection { hooksInstalled: boolean; pathMismatch: boolean }
export interface HarnessInspection {
  codex: HookInspection & { detected: boolean; hooksPath: string; configPath: string; featureHooksEnabled: boolean }
  antigravity: HookInspection & { detected: boolean; hooksPath: string }
  dsh: { detected: boolean; enabled: boolean; sessionsDir: string }
  zcode: HookInspection & { configPath: string; commands: HookCommand[] }
}
export interface Inspection extends ConfigSummary {
  configExists: boolean
  defaultDeviceId: string
  defaultDeviceName: string
  currentBinary: string
  daemonRunning: boolean
  harnesses: HarnessInspection
}
export interface HooksResult {
  ok: true
  results: {
    harness: ManagedHarness
    path: string
    changed: boolean
    featureHooksEnabled?: boolean
    commands?: HookCommand[]
    message?: string
  }[]
}
export interface HookOptions { enableCodexFeature?: boolean; zcodeConfigPath?: string }

export interface UpdateSettingsInput {
  updateSource: 'github' | 'mirror'
  updateMirrorUrl: string
  includePrerelease: boolean
}
export type UpdatePhase = 'idle' | 'checking' | 'available' | 'up-to-date' | 'downloading' |
  'verifying' | 'ready' | 'installing' | 'error'
export interface UpdateState {
  currentTag: string
  repo: string
  phase: UpdatePhase
  latestTag: string
  latestName: string
  publishedAt: string
  releaseNotes: string
  releaseUrl: string
  assetName: string
  assetSize: number
  downloadedBytes: number
  totalBytes: number
  speedBytesPerSec: number
  usedMirror: boolean
  downloadedPath: string
  installAction: 'auto' | 'manual'
  manualHint: string
  error: string
  checkedAt: number
}
export interface Preferences extends UpdateSettingsInput {
  zcodeConfigPath: string
  zcodeCheckedEvents: string[]
  paused: boolean
  onboardingCompleted: boolean
}
export interface SetupInput {
  relayUrl: string
  token: string
  deviceId: string
  deviceName: string
  dshSessionsDir: string
  zcodeConfigPath: string
}
export interface SetupProgress {
  step: 0 | 1 | 2
  phase: 'working' | 'failed' | 'complete'
  message: string
}
export interface DesktopSnapshot {
  revision: number
  version: string
  hostname: string
  prefs: Preferences
  update: UpdateState
  inspection: Inspection | null
  status: StatusSnapshot | null
  error: string
  statusError: string
  autostart: boolean
  busy: boolean
  progress: SetupProgress | null
}
export type LogSource = '应用' | '代理输出' | '代理错误'
export interface LogEntry { id: number; at: string; source: LogSource; text: string }

export interface DesktopAPI {
  snapshot(): Promise<DesktopSnapshot>
  configure(input: SetupInput): Promise<void>
  setPaused(paused: boolean): Promise<void>
  setAutostart(enabled: boolean): Promise<void>
  setHarness(harness: Harness, enabled: boolean): Promise<void>
  pickZcodeFile(): Promise<string | null>
  useZcodeFile(path: string): Promise<void>
  setZcodeEvent(event: string, checked: boolean): Promise<void>
  copyCommand(event: string): Promise<void>
  checkUpdate(): Promise<void>
  downloadUpdate(): Promise<void>
  installUpdate(): Promise<void>
  saveUpdateSettings(input: UpdateSettingsInput): Promise<void>
  openReleasePage(): Promise<void>
  revealUpdateFile(): Promise<void>
  copyUpdateCommand(): Promise<void>
  logs(): Promise<LogEntry[]>
  clearLogs(): Promise<void>
  copyLogs(): Promise<void>
  refresh(): Promise<void>
  hide(): Promise<void>
  quit(): Promise<void>
  onSnapshot(listener: (state: DesktopSnapshot) => void): () => void
  onLogs(listener: (entries: LogEntry[]) => void): () => void
}
export type DesktopActions = Omit<DesktopAPI, 'onSnapshot' | 'onLogs'>
export type Reply<T> = { ok: true; value: T } | { ok: false; error: string }
