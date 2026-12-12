import type { DesktopAPI } from '../shared/types.ts'

declare global {
  interface Window { vibeDesktop: DesktopAPI }
}
export {}
