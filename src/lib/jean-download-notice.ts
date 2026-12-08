import { toast } from 'sonner'
import { getBundleType, getVersion } from '@tauri-apps/api/app'
import { logger } from '@/lib/logger'
import { openExternal } from '@/lib/platform'
import {
  JEAN_DOWNLOAD_URL,
  compareVersions,
  fetchLatestReleaseVersion,
} from '@/lib/app-update'

/** This install's bundle type (`appimage`, `deb`, `nsis`, …), or null. */
export async function currentBundleType(): Promise<string | null> {
  try {
    return await getBundleType()
  } catch {
    return null
  }
}

/** Shows a toast that stays until closed: download Jean `version` from jean.build. */
export function showJeanDownloadNotice(version: string): void {
  toast.info(`Jean ${version} is available`, {
    id: 'jean-download-notice',
    description:
      'This install cannot update itself. Download the latest Jean from jean.build.',
    duration: Infinity,
    closeButton: true,
    action: {
      label: 'Download',
      onClick: () => void openExternal(JEAN_DOWNLOAD_URL),
    },
  })
}

/**
 * After an update check or install failed: when a newer release exists, the
 * update did not happen, so send the user to jean.build. A failure to reach
 * GitHub (offline) shows nothing.
 */
export async function noticeIfNewerRelease(): Promise<boolean> {
  const latest = await fetchLatestReleaseVersion()
  if (!latest) return false
  try {
    if (compareVersions(latest, await getVersion()) <= 0) return false
  } catch (error) {
    logger.warn('Failed to read the app version', { error })
    return false
  }
  showJeanDownloadNotice(latest)
  return true
}
