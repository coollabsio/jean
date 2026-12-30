/**
 * Attachment looks shared by the composer (pending) and the chat (sent), so an
 * attachment does not change its look when the prompt is sent.
 */
export const IMAGE_THUMBNAIL_CLASS =
  'h-16 w-16 object-cover rounded-md border border-border/50 bg-muted cursor-pointer hover:border-foreground/20 transition-colors'

export const FILE_CHIP_CLASS =
  'group relative flex items-center gap-1.5 rounded-md bg-muted/50 px-2 py-1 text-sm'
