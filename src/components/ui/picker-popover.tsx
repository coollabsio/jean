import type { ComponentProps, ReactNode } from 'react'
import {
  BOTTOM_SHEET_SAFE_PADDING_CLASS,
  BottomSheet,
} from '@/components/ui/bottom-sheet'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useIsMobile } from '@/hooks/use-mobile'
import { cn } from '@/lib/utils'

/**
 * A picker or a small form behind a button: a popover on desktop, the standard bottom
 * sheet on mobile. The children own their scroll area.
 */
export function PickerPopover({
  open,
  onOpenChange,
  trigger,
  tooltip,
  title,
  description,
  fullHeight = true,
  children,
  ...contentProps
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** One button element. It must forward its ref and props. */
  trigger: ReactNode
  /** Desktop only */
  tooltip?: ReactNode
  /** Header of the mobile sheet */
  title: string
  /** Screen reader text of the mobile sheet */
  description: string
  /** False: the mobile sheet is only as high as its content */
  fullHeight?: boolean
  children: ReactNode
} & Pick<
  ComponentProps<typeof PopoverContent>,
  'align' | 'className' | 'onKeyDown'
>) {
  const isMobile = useIsMobile()

  if (isMobile) {
    return (
      <BottomSheet
        open={open}
        onOpenChange={onOpenChange}
        title={title}
        description={description}
        trigger={trigger}
        fullHeight={fullHeight}
        scrollBody={false}
      >
        <div
          className={cn(
            'flex min-h-0 flex-1 flex-col',
            BOTTOM_SHEET_SAFE_PADDING_CLASS
          )}
        >
          {children}
        </div>
      </BottomSheet>
    )
  }

  const popoverTrigger = <PopoverTrigger asChild>{trigger}</PopoverTrigger>
  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      {tooltip ? (
        <Tooltip>
          <TooltipTrigger asChild>{popoverTrigger}</TooltipTrigger>
          <TooltipContent>{tooltip}</TooltipContent>
        </Tooltip>
      ) : (
        popoverTrigger
      )}
      <PopoverContent {...contentProps}>{children}</PopoverContent>
    </Popover>
  )
}
