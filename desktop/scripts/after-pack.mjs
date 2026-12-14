import { execFileSync } from 'node:child_process'
import { join } from 'node:path'

export default function afterPack(context) {
  if (context.electronPlatformName !== 'darwin' || process.platform !== 'darwin') return
  const name = context.packager?.appInfo?.productFilename || 'Vibe Light'
  const bundle = join(context.appOutDir, name + '.app')
  execFileSync('/usr/bin/codesign', ['--force', '--deep', '--sign', '-', bundle], { stdio: 'inherit' })
}
