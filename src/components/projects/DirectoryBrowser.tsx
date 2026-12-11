import { useCallback, useEffect, useState } from 'react'
import { Check } from '@/components/icons/reicon'
import { toast } from 'sonner'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  MOBILE_FULLSCREEN_SAFE_AREA_CLASS,
} from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { buildProjectDestination } from '@/lib/project-destination'
import { FolderPicker } from './FolderPicker'

type DirectoryBrowserMode = 'select' | 'save'

interface DirectoryBrowserProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  onSelect: (path: string) => void
  mode: DirectoryBrowserMode
  title?: string
  description?: string
  defaultName?: string
  initialPath?: string
  /** Server whose filesystem is browsed; `undefined` means the active transport. */
  serverId: string | undefined
}

/** Size shared by every folder-picking dialog (New Project, this browser). */
export const FOLDER_DIALOG_CONTENT_CLASS = `!w-screen !h-dvh !max-w-screen !max-h-none !rounded-none sm:!w-full sm:!max-w-xl sm:!h-[680px] sm:!max-h-[85vh] sm:!rounded-lg flex flex-col gap-3 overflow-hidden ${MOBILE_FULLSCREEN_SAFE_AREA_CLASS}`

export function DirectoryBrowser({
  open,
  onOpenChange,
  onSelect,
  mode,
  title,
  description,
  defaultName,
  initialPath,
  serverId,
}: DirectoryBrowserProps) {
  const [currentPath, setCurrentPath] = useState<string | null>(null)
  const [nameInput, setNameInput] = useState(defaultName ?? '')

  useEffect(() => {
    if (!open) return
    setNameInput(defaultName ?? '')
    setCurrentPath(null)
  }, [defaultName, open])

  const handleConfirm = useCallback(() => {
    if (!currentPath) return
    if (mode === 'select') {
      onSelect(currentPath)
      onOpenChange(false)
      return
    }
    const trimmedName = nameInput.trim()
    if (!trimmedName) {
      toast.error('Please enter a folder name.')
      return
    }
    onSelect(buildProjectDestination(currentPath, trimmedName))
    onOpenChange(false)
  }, [currentPath, mode, nameInput, onOpenChange, onSelect])

  const finalPath =
    currentPath && mode === 'save' && nameInput.trim()
      ? buildProjectDestination(currentPath, nameInput.trim())
      : currentPath

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className={FOLDER_DIALOG_CONTENT_CLASS}>
        <DialogHeader>
          <DialogTitle>{title ?? 'Browse directories'}</DialogTitle>
          <DialogDescription>
            {description ??
              (mode === 'select'
                ? 'Navigate the server filesystem and choose a folder.'
                : 'Choose a parent folder, then enter a name.')}
          </DialogDescription>
        </DialogHeader>

        {mode === 'save' && (
          <div className="space-y-1.5">
            <Label htmlFor="directory-browser-name" className="text-xs">
              Folder name
            </Label>
            <Input
              id="directory-browser-name"
              value={nameInput}
              onChange={e => setNameInput(e.target.value)}
              onKeyDown={e => {
                if (e.key === 'Enter') {
                  e.preventDefault()
                  handleConfirm()
                }
              }}
              placeholder="my-project"
            />
          </div>
        )}

        {open && (
          <FolderPicker
            serverId={serverId}
            initialPath={initialPath}
            onPathChange={setCurrentPath}
          />
        )}

        <DialogFooter className="items-center gap-2 sm:justify-between">
          <p
            className="min-w-0 max-w-full truncate font-mono text-xs text-muted-foreground"
            title={finalPath ?? undefined}
          >
            {finalPath}
          </p>
          <div className="flex shrink-0 justify-end gap-2">
            <Button variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button onClick={handleConfirm} disabled={!currentPath}>
              <Check className="h-4 w-4" />
              {mode === 'select' ? 'Select current folder' : 'Choose location'}
            </Button>
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
