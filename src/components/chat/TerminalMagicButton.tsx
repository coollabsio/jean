import { Wand2 } from '@/components/icons/reicon'
import { Kbd } from '@/components/ui/kbd'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useUIStore } from '@/store/ui-store'
import { DEFAULT_KEYBINDINGS, formatShortcutDisplay } from '@/types/keybindings'

/**
 * Opens the Magic palette from a terminal session's toolbar.
 *
 * Terminal sessions have no composer, so they lose the Magic button that lives
 * in the chat toolbar. This puts it back in the session header. It opens the
 * same `MagicModal` — one palette, one set of shortcuts — rather than a
 * parallel menu that would drift out of sync with it.
 *
 * Renders nothing for Jean Chat sessions, which still have the composer button.
 */
interface TerminalMagicButtonProps {
  sessionId: string | null | undefined
}

export function TerminalMagicButton({ sessionId }: TerminalMagicButtonProps) {
  const setMagicModalOpen = useUIStore(state => state.setMagicModalOpen)
  const surface = useUIStore(state =>
    sessionId ? state.sessionPrimarySurface[sessionId] : undefined
  )

  if (surface !== 'terminal') return null

  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          variant="ghost"
          size="sm"
          className="h-7 px-2 text-xs"
          aria-label="Magic"
          onClick={() => setMagicModalOpen(true)}
        >
          <Wand2 className="h-3 w-3" />
        </Button>
      </TooltipTrigger>
      <TooltipContent>
        Magic{' '}
        <Kbd className="ml-1">
          {formatShortcutDisplay(DEFAULT_KEYBINDINGS.open_magic_modal)}
        </Kbd>
      </TooltipContent>
    </Tooltip>
  )
}
