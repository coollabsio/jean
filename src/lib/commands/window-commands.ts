import { Maximize, Minus, Minimize, Square, X } from '@/components/icons/reicon'

import type { AppCommand } from './types'
import { isDesktopWindow } from '@/lib/environment'
import { requestAppQuit } from '@/lib/window-close'
import {
  minimizeWindow,
  setWindowFullScreen,
  toggleMaximizeWindow,
} from '@/lib/native-window'

export const windowCommands: AppCommand[] = [
  {
    id: 'window-close',
    label: 'Close Window',
    icon: X,
    group: 'window',
    execute: async () => {
      if (!isDesktopWindow()) return
      // Use destroy-based quit so Windows doesn't silently ignore close() when
      // an async onCloseRequested handler is registered (loading or otherwise).
      await requestAppQuit()
    },
  },
  {
    id: 'window-minimize',
    label: 'Minimize Window',
    icon: Minus,
    group: 'window',
    execute: async () => {
      if (!isDesktopWindow()) return
      await minimizeWindow()
    },
  },
  {
    id: 'window-fullscreen',
    label: 'Enter Fullscreen',
    icon: Maximize,
    group: 'window',
    execute: async () => {
      if (!isDesktopWindow()) return
      await setWindowFullScreen(true)
    },
  },
  {
    id: 'window-exit-fullscreen',
    label: 'Exit Fullscreen',
    icon: Minimize,
    group: 'window',
    execute: async () => {
      if (!isDesktopWindow()) return
      await setWindowFullScreen(false)
    },
  },
  {
    id: 'window-toggle-maximize',
    label: 'Toggle Maximize',
    icon: Square,
    group: 'window',
    execute: async () => {
      if (!isDesktopWindow()) return
      await toggleMaximizeWindow()
    },
  },
]
