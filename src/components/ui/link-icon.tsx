import {
  CodeFile,
  Database,
  File,
  FilePdf,
  FileText,
  FileZip,
  Globe,
  Image,
  Lock,
  MusicNote,
  Setting,
  TerminalSquare,
  Video,
  type LucideIcon,
} from '@/components/icons/reicon'
import { getLinkIcon, type FileIconCategory } from '@/lib/link-icon'

const CATEGORY_ICONS: Record<FileIconCategory, LucideIcon> = {
  code: CodeFile,
  shell: TerminalSquare,
  config: Setting,
  data: Database,
  text: FileText,
  pdf: FilePdf,
  image: Image,
  video: Video,
  audio: MusicNote,
  archive: FileZip,
  lock: Lock,
  file: File,
}

// Decorative: inside the link (so it is clickable), hidden from screen
// readers, and with no text, so copied selections stay unchanged.
// The parent link has `group/link`: icons stay muted until it is hovered.
const ICON_CLASS =
  'mr-1 inline-block size-[1em] shrink-0 select-none align-[-0.125em] text-muted-foreground transition-colors group-hover/link:text-foreground'

/** Icon before a markdown link: a globe for web links, else the file type. */
export function LinkIcon({ href }: { href: string | undefined }) {
  const kind = getLinkIcon(href)
  if (!kind) return null
  const Icon = kind.type === 'web' ? Globe : CATEGORY_ICONS[kind.category]
  return (
    <Icon
      aria-hidden="true"
      data-link-icon={kind.type === 'web' ? 'web' : kind.category}
      className={ICON_CLASS}
    />
  )
}
