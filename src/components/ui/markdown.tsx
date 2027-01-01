import {
  Suspense,
  memo,
  useState,
  useCallback,
  useRef,
  useMemo,
  useContext,
  createContext,
  Children,
  cloneElement,
  isValidElement,
  type ReactNode,
  type ReactElement,
} from 'react'
import type { Components } from 'react-markdown'
import ReactMarkdown from 'react-markdown'
import rehypeRaw from 'rehype-raw'
import rehypeSanitize, { defaultSchema } from 'rehype-sanitize'
import type { Options as ReactMarkdownOptions } from 'react-markdown'
import { rehypeRecap } from '@/lib/rehype-recap'
import remarkGfm from 'remark-gfm'
import remend from 'remend'
import { remarkFixInterruptedLists } from '@/lib/remark-fix-interrupted-lists'
import { remarkLinkInlineCodeUrls } from '@/lib/remark-link-inline-code-urls'
import {
  Copy,
  Check,
  ListChecks,
  Thumbtack,
  Trash2,
} from '@/components/icons/reicon'
import { MarkdownIcon } from '@/components/icons/MarkdownIcon'
import { toast } from 'sonner'
import { copyToClipboard } from '@/lib/clipboard'
import { extractFilePath, openLocalFile } from '@/lib/local-file'
import {
  Tooltip,
  TooltipTrigger,
  TooltipContent,
} from '@/components/ui/tooltip'
import { Checkbox } from '@/components/ui/checkbox'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { Popover, PopoverAnchor, PopoverContent } from '@/components/ui/popover'
import { cn } from '@/lib/utils'
import { useChatStore } from '@/store/chat-store'
import { useIsMobile } from '@/hooks/use-mobile'
import { parseServerResourceKey } from '@/lib/server-resource'
import { lazyWithPreload } from '@/lib/lazy-preload'
import { tableToMarkdown, setTableRowInPrompt } from '@/lib/table-rows-prompt'
import { useImageSrc } from './use-image-src'
import { parseMediaLink } from '@/lib/media-link'
import { ChatMediaLink } from './chat-media-link'
import { LinkIcon } from './link-icon'
import {
  isRemoteImageLoaded,
  isRemoteUrl,
  markRemoteImageLoaded,
} from '@/lib/remote-image'
import { Download, ImageIcon } from '@/components/icons/reicon'
import { ScreenshotGallery } from './screenshot-gallery'
import { openImageGallery } from '@/components/chat/ImageGallery'
import { parseScreenshotPaths } from '@/lib/screenshot-blocks'

export const MermaidBlock = lazyWithPreload(() =>
  import('./mermaid-block').then(module => ({ default: module.MermaidBlock }))
)
const MarkdownStreamingContext = createContext(false)

interface MarkdownProps {
  children: string
  /**
   * Enable streaming mode: auto-closes incomplete markdown and skips the
   * expensive rehype-raw HTML pass (raw HTML shows as literal text until the
   * completed message re-renders without `streaming`).
   */
  streaming?: boolean
  className?: string
  /** Rendering context (tool-call keeps the same ordered-list gutter as chat). */
  variant?: 'chat' | 'tool-call'
  /** Chat message ID — enables per-table checklist persistence when set */
  messageId?: string
  /** Owning session ID — required alongside messageId for checklist persistence */
  sessionId?: string
  /** Smaller mobile heading + spacing for narrow modal contexts */
  compact?: boolean
  /** Compact chat removes the Recap heading before rendering. */
  recapBody?: boolean
  /**
   * Fixed key for every table in this markdown. Used to render a pinned table
   * outside its message so checklist and pin state stay shared.
   */
  tableKey?: string
}

interface MarkdownTableContextValue {
  messageId: string | null
  sessionId: string | null
  tableKey: string | null
  source: string
}

const MarkdownTableContext = createContext<MarkdownTableContextValue>({
  messageId: null,
  sessionId: null,
  tableKey: null,
  source: '',
})

interface TableRowsContextValue {
  /** Checked row indices, or null when checklist mode is off */
  checkedRows: Set<number> | null
  onToggle: (rowIndex: number) => void
  /** Rows added to the prompt chip, or null when rows cannot be added */
  promptRows: Set<number> | null
  /** Notes for rows in the prompt chip, by row index */
  promptNotes: Record<number, string>
  /** Add or update a row in the prompt; `note === null` removes it */
  onSetPromptRow: (rowIndex: number, note: string | null) => void
}

const TableRowsContext = createContext<TableRowsContextValue>({
  checkedRows: null,
  onToggle: () => undefined,
  promptRows: null,
  promptNotes: {},
  onSetPromptRow: () => undefined,
})

function extractText(node: ReactNode): string {
  if (typeof node === 'string') return node
  if (Array.isArray(node)) return node.map(extractText).join('')
  if (node && typeof node === 'object' && 'props' in node) {
    return extractText(
      (node as { props: { children?: ReactNode } }).props.children
    )
  }
  return ''
}

function openLocalFileLink(href: string | undefined): boolean {
  if (!href || href.startsWith('#') || /^[a-z][a-z\d+.-]*:/i.test(href)) {
    return false
  }

  let path = href
  try {
    path = decodeURIComponent(href)
  } catch {
    // Malformed percent-escape (e.g. a lone `%`) — use the raw href
  }
  return openLocalFile(path)
}

function openFilePath(path: string) {
  if (!openLocalFile(path)) toast.error('Cannot resolve file path')
}

function handleFilePathClick(event: React.MouseEvent<HTMLElement>) {
  // Keep drag-to-select usable: only a plain click opens the file.
  if (window.getSelection()?.toString().trim()) return
  const path = event.currentTarget.dataset.filePath
  if (path) openFilePath(path)
}

function CodeBlock({ children }: { children: ReactNode }) {
  const [copied, setCopied] = useState(false)
  const streaming = useContext(MarkdownStreamingContext)
  const { sessionId } = useContext(MarkdownTableContext)
  const code = Children.toArray(children)[0]
  const languages =
    (isValidElement<{ className?: string }>(code) &&
      code.props.className?.split(/\s+/)) ||
    []
  const isMermaid = languages.includes('language-mermaid')
  const isScreenshots = languages.includes('language-screenshots')

  const handleCopy = useCallback(() => {
    const text = extractText(children)
    copyToClipboard(text)
    toast.success('Copied to clipboard')
    setCopied(true)
    setTimeout(() => setCopied(false), 2000)
  }, [children])

  if (isScreenshots && !streaming) {
    const paths = parseScreenshotPaths(extractText(children))
    if (paths.length > 0) {
      return (
        <ScreenshotGallery
          paths={paths}
          sessionId={sessionId ?? undefined}
          serverId={
            sessionId ? parseServerResourceKey(sessionId)?.serverId : undefined
          }
        />
      )
    }
  }

  if (isMermaid && !streaming) {
    return (
      <Suspense
        fallback={
          <pre className="my-5 overflow-x-auto rounded-lg bg-muted p-4 text-sm">
            {children}
          </pre>
        }
      >
        <MermaidBlock source={extractText(children)} />
      </Suspense>
    )
  }

  return (
    <div className="relative my-5 min-w-0 max-w-full">
      <pre className="max-w-full overflow-x-auto rounded-lg bg-muted p-4 pr-10 text-sm">
        {children}
      </pre>
      <Tooltip>
        <TooltipTrigger asChild>
          <button
            type="button"
            onClick={handleCopy}
            aria-label="Copy code"
            className="absolute right-2 top-2 opacity-50 hover:opacity-100 transition-opacity p-1.5 rounded-md hover:bg-background/80 text-muted-foreground hover:text-foreground cursor-pointer"
          >
            {copied ? (
              <Check className="size-4" />
            ) : (
              <Copy className="size-4" />
            )}
          </button>
        </TooltipTrigger>
        <TooltipContent>Copy code</TooltipContent>
      </Tooltip>
    </div>
  )
}

function extractTableData(table: HTMLTableElement): string[][] {
  return Array.from(table.querySelectorAll('tr')).map(row =>
    Array.from(row.querySelectorAll('th, td')).flatMap(cell =>
      (cell as HTMLElement).dataset.checklistCell
        ? []
        : // Collapse whitespace: inline SVG icons (link icons) add
          // formatting whitespace to textContent.
          [(cell.textContent ?? '').replace(/\s+/g, ' ').trim()]
    )
  )
}

function tableToTsv(data: string[][]): string {
  return data.map(row => row.join('\t')).join('\n')
}

function MarkdownImage({
  src,
  alt,
  width,
  height,
}: {
  src?: string
  alt?: string
  width?: string | number
  height?: string | number
}) {
  const { sessionId } = useContext(MarkdownTableContext)
  const serverId = sessionId
    ? parseServerResourceKey(sessionId)?.serverId
    : undefined
  const [loaded, setLoaded] = useState(() => isRemoteImageLoaded(src))
  const blocked = !loaded && isRemoteUrl(src)
  const imageSrc = useImageSrc(blocked ? undefined : src, serverId)
  if (blocked && src) {
    return (
      <RemoteImagePlaceholder
        src={src}
        alt={alt}
        onLoad={() => {
          markRemoteImageLoaded(src)
          setLoaded(true)
        }}
      />
    )
  }

  // Raw HTML images with an explicit size stay on the text line. Small ones
  // are icons (for example the CodeRabbit severity and <summary> icons).
  const sized = Boolean(width || height)
  const sizes = [Number(width), Number(height)].filter(size => size > 0)
  const isIcon = sizes.length > 0 && Math.max(...sizes) <= ICON_MAX_PX
  const image = (
    <img
      src={imageSrc}
      alt={alt || ''}
      width={width}
      height={height}
      className={cn(
        sized ? 'inline-block align-text-bottom max-w-full' : 'my-4 rounded-md',
        !isIcon && 'max-w-full h-auto'
      )}
    />
  )
  if (isIcon || !src) return image

  return (
    <button
      type="button"
      data-chat-media=""
      aria-label={alt ? `Open image: ${alt}` : 'Open image'}
      onClick={e => {
        // Images inside links open the preview, not the link
        e.preventDefault()
        e.stopPropagation()
        openImageGallery({ serverId, paths: [src], initialPath: src })
      }}
      className="max-w-full cursor-zoom-in rounded-md focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      {image}
    </button>
  )
}

/**
 * Remote images load only on click, so a reply cannot make Jean contact a
 * site by itself (tracking pixels, data in URLs). A button, not a link: it
 * can sit inside a markdown link (badges), like the image preview button.
 */
function RemoteImagePlaceholder({
  src,
  alt,
  onLoad,
}: {
  src: string
  alt?: string
  onLoad: () => void
}) {
  let host = ''
  try {
    host = new URL(src, window.location.href).host
  } catch {
    // Unparsable URL: show the label only
  }
  return (
    <button
      type="button"
      title={`Load image from ${src}`}
      aria-label={`Load image: ${alt || 'Image'}${host ? ` from ${host}` : ''}`}
      data-chat-media=""
      data-remote-placeholder=""
      onClick={event => {
        event.preventDefault()
        event.stopPropagation()
        onLoad()
      }}
      className="group/remote inline-flex max-w-full cursor-pointer items-stretch overflow-hidden rounded-md border border-border/60 bg-muted/40 align-middle text-xs text-muted-foreground transition-colors hover:border-border focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      <span className="flex min-w-0 items-center gap-1.5 px-2 py-0.5">
        <ImageIcon aria-hidden="true" className="size-3.5 shrink-0" />
        <span className="truncate">
          {alt || 'Image'}
          {host && <span className="opacity-70"> · {host}</span>}
        </span>
      </span>
      {/* The action is its own segment, so it does not read as part of the label. */}
      <span className="flex shrink-0 items-center gap-1 border-l border-border/60 bg-background px-2 py-0.5 font-medium text-foreground transition-colors group-hover/remote:bg-accent">
        <Download aria-hidden="true" className="size-3.5" />
        Load
      </span>
    </button>
  )
}

/** Open an in-page anchor (footnotes) without leaving the chat. */
function scrollToAnchor(event: React.MouseEvent<HTMLAnchorElement>) {
  const id = decodeURIComponent(event.currentTarget.hash.slice(1))
  const root = event.currentTarget.closest('.markdown')
  if (!id || !root) return
  event.preventDefault()
  // The sanitizer prefixes ids with `user-content-` (DOM clobbering).
  const target =
    root.querySelector(`#${CSS.escape(`user-content-${id}`)}`) ??
    root.querySelector(`#${CSS.escape(id)}`)
  target?.scrollIntoView({ block: 'center' })
}

function MarkdownLink({
  href,
  children,
}: {
  href?: string
  children?: ReactNode
}) {
  const streaming = useContext(MarkdownStreamingContext)
  const { sessionId } = useContext(MarkdownTableContext)
  // A link around an image (badge, screenshot) already shows the image.
  const imageOnly = Children.toArray(children).every(child =>
    typeof child === 'string'
      ? !child.trim()
      : isValidElement(child) && child.type === MarkdownImage
  )
  if (href?.startsWith('#')) {
    return (
      <a
        href={href}
        onClick={scrollToAnchor}
        className="underline underline-offset-2 hover:text-foreground"
      >
        {children}
      </a>
    )
  }
  const link = (
    <a
      href={href}
      onClick={event => {
        if (openLocalFileLink(href)) event.preventDefault()
      }}
      className="group/link underline underline-offset-2 hover:text-foreground"
      target="_blank"
      rel="noopener noreferrer"
    >
      {!imageOnly && <LinkIcon href={href} />}
      {children}
    </a>
  )
  const media = href && !imageOnly && !streaming ? parseMediaLink(href) : null
  if (!media) return link
  return (
    <ChatMediaLink
      media={media}
      sessionId={sessionId}
      label={extractText(children)}
    >
      {link}
    </ChatMediaLink>
  )
}

/** Largest sized raw HTML image that still counts as an inline icon */
const ICON_MAX_PX = 64

/**
 * Prepend leading cells into a row by cloning the tr element. Each leading
 * cell must carry data-checklist-cell so extraction ignores it for markdown /
 * TSV copy.
 */
function cloneRowWithLeadingCells(
  row: ReactNode,
  leading: ReactNode[]
): ReactNode {
  if (!isValidElement(row) || leading.length === 0) return row
  const rowEl = row as ReactElement<{ children?: ReactNode }>
  const original = rowEl.props.children
  return cloneElement(rowEl, {}, [...leading, original])
}

const CHECKLIST_THEAD_LEADING = (
  <th
    key="__checklist__"
    data-checklist-cell="true"
    className="w-10 px-2"
    aria-hidden
  />
)

const TABLE_MEDIA = 'img, video, audio, [data-chat-media]'

/** Clicks on these elements keep their own action and do not pick the row. */
const ROW_CLICK_IGNORE = `a, button, input, textarea, label, [role="checkbox"], [data-file-path], ${TABLE_MEDIA}`

interface PromptRowProps {
  row: ReactElement<{ className?: string }>
  rowIndex: number
  inPrompt: boolean
  note: string
  onSave: (rowIndex: number, note: string | null) => void
}

/** Move focus to the previous or next prompt row in the same table body. */
function focusSiblingRow(row: HTMLElement, step: 1 | -1) {
  const sibling =
    step === 1 ? row.nextElementSibling : row.previousElementSibling
  if (sibling instanceof HTMLElement) sibling.focus()
}

/**
 * Table row that adds itself to the prompt chip on click and opens a small
 * form under the row, with focus in the note field. The form also edits the
 * note of a row that is already in the prompt, or removes the row.
 *
 * Keyboard: Up/Down move between rows, Enter opens the note form (a second
 * Enter adds the row to the prompt), Delete/Backspace remove the row.
 *
 * Closing the form: Enter/Save keep the note, Escape discards it. After a
 * click-opened form, Enter/Save move focus to the chat input; otherwise focus
 * returns to the row. A click outside keeps a changed note, and leaves focus
 * where the click put it.
 */
function PromptRow({ row, rowIndex, inPrompt, note, onSave }: PromptRowProps) {
  const [open, setOpen] = useState(false)
  const [draft, setDraft] = useState(note)
  const rowRef = useRef<HTMLElement>(null)
  const noteRef = useRef<HTMLTextAreaElement>(null)
  // Where focus goes when the form closes from inside (Enter, Save, Remove,
  // Escape). Null after a click outside: focus stays where the click put it.
  const closeFocusRef = useRef<'row' | 'chat' | null>(null)
  // A click opened the form, and the click added the row to the prompt.
  const fromClickRef = useRef(false)
  const isMobile = useIsMobile()
  const rowNumber = rowIndex + 1

  const openForm = (fromClick: boolean) => {
    closeFocusRef.current = null
    fromClickRef.current = fromClick
    setDraft(note)
    setOpen(true)
  }
  const closeForm = (focus: 'row' | 'chat' | null) => {
    closeFocusRef.current = focus
    setOpen(false)
  }
  const saveNote = () => {
    if (!inPrompt || draft.trim() !== note) onSave(rowIndex, draft)
    // Skip the chat input on mobile to avoid the on-screen keyboard popup.
    closeForm(fromClickRef.current && !isMobile ? 'chat' : 'row')
  }

  return (
    <Popover
      open={open}
      onOpenChange={next => {
        if (next) return
        // Only a click or focus outside the form gets here (Escape is
        // handled below). Keep a changed note instead of losing it.
        const added = inPrompt || fromClickRef.current
        if (added && draft.trim() !== note) onSave(rowIndex, draft)
        closeForm(null)
      }}
    >
      <PopoverAnchor asChild>
        {cloneElement(row, {
          ref: rowRef,
          className: cn(
            row.props.className,
            'cursor-pointer transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/50',
            inPrompt
              ? 'bg-primary/10 shadow-[inset_3px_0_0_var(--primary)] hover:bg-primary/15'
              : 'hover:bg-muted/50 focus-visible:bg-muted/50'
          ),
          tabIndex: 0,
          'aria-selected': inPrompt,
          title: note || undefined,
          onClick: (event: React.MouseEvent<HTMLElement>) => {
            const target = event.target as HTMLElement
            if (target.closest(ROW_CLICK_IGNORE)) return
            if (window.getSelection()?.toString()) return
            if (open) {
              // A click on the row of the open form keeps the form open.
              noteRef.current?.focus()
              return
            }
            if (!inPrompt) onSave(rowIndex, '')
            openForm(true)
          },
          onKeyDown: (event: React.KeyboardEvent<HTMLElement>) => {
            if (event.target !== event.currentTarget) return
            if (event.metaKey || event.ctrlKey || event.altKey) return
            const row = event.currentTarget
            if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
              focusSiblingRow(row, event.key === 'ArrowDown' ? 1 : -1)
            } else if (event.key === 'Enter' || event.key === ' ') {
              openForm(false)
            } else if (event.key === 'Delete' || event.key === 'Backspace') {
              if (inPrompt) onSave(rowIndex, null)
            } else {
              return
            }
            event.preventDefault()
            event.stopPropagation()
          },
        } as Record<string, unknown>)}
      </PopoverAnchor>
      <PopoverContent
        align="start"
        className="w-72 p-1.5"
        // React bubbles portal events through the component tree: a long
        // press in the note field would open the message context menu, which
        // takes focus and closes this form (text selection on mobile).
        onPointerDown={event => event.stopPropagation()}
        onContextMenu={event => event.stopPropagation()}
        onInteractOutside={event => {
          // The row is the anchor: a click on it must not close the form.
          if (rowRef.current?.contains(event.target as Node)) {
            event.preventDefault()
          }
        }}
        onEscapeKeyDown={event => {
          event.preventDefault()
          closeForm('row')
        }}
        onCloseAutoFocus={event => {
          // Radix runs this after the close animation. After a click outside,
          // focus is already on the clicked element (another row's form, the
          // chat input): never pull it back.
          event.preventDefault()
          if (closeFocusRef.current === 'chat') {
            window.dispatchEvent(new CustomEvent('focus-chat-input'))
          } else if (closeFocusRef.current === 'row') {
            rowRef.current?.focus({ preventScroll: true })
          }
        }}
      >
        <form
          className="relative"
          onSubmit={event => {
            event.preventDefault()
            saveNote()
          }}
        >
          <Textarea
            ref={noteRef}
            aria-label={
              inPrompt
                ? `Row ${rowNumber} is in the prompt. Note (optional)`
                : `Add row ${rowNumber} to the prompt. Note (optional)`
            }
            value={draft}
            onChange={event => setDraft(event.target.value)}
            onKeyDown={event => {
              if (event.key === 'Enter' && !event.shiftKey) {
                event.preventDefault()
                saveNote()
              }
            }}
            placeholder="Note (optional)"
            rows={2}
            className="min-h-0 resize-none border-0 bg-transparent py-1.5 pr-16 text-sm shadow-none focus-visible:ring-0 dark:bg-transparent"
            autoFocus
            onFocus={event => {
              const end = event.currentTarget.value.length
              event.currentTarget.setSelectionRange(end, end)
            }}
          />
          <div className="absolute right-1 bottom-1 flex gap-1">
            {inPrompt && (
              <Button
                type="button"
                variant="ghost"
                size="icon"
                className="size-7 text-muted-foreground hover:text-destructive"
                aria-label="Remove"
                title="Remove from prompt"
                onClick={() => {
                  onSave(rowIndex, null)
                  closeForm('row')
                }}
              >
                <Trash2 className="size-3.5" />
              </Button>
            )}
            <Button
              type="submit"
              size="icon"
              className="size-7"
              aria-label={inPrompt ? 'Save' : 'Add'}
              title={inPrompt ? 'Save note' : 'Add to prompt'}
            >
              <Check className="size-3.5" />
            </Button>
          </div>
        </form>
      </PopoverContent>
    </Popover>
  )
}

function ChecklistAwareThead({ children }: { children?: ReactNode }) {
  const { checkedRows } = useContext(TableRowsContext)
  const augmented = checkedRows
    ? Children.map(children, row =>
        cloneRowWithLeadingCells(row, [CHECKLIST_THEAD_LEADING])
      )
    : children
  return <thead className="bg-muted/30">{augmented}</thead>
}

function ChecklistAwareTbody({ children }: { children?: ReactNode }) {
  const { checkedRows, onToggle, promptRows, promptNotes, onSetPromptRow } =
    useContext(TableRowsContext)
  if (!checkedRows && !promptRows) {
    return <tbody>{children}</tbody>
  }
  let rowIdx = 0
  const augmented = Children.map(children, row => {
    if (!isValidElement(row)) return row
    const idx = rowIdx++
    const withCells = checkedRows
      ? cloneRowWithLeadingCells(row, [
          <td
            key="__checklist__"
            data-checklist-cell="true"
            className="w-10 px-2 align-middle"
          >
            <Checkbox
              checked={checkedRows.has(idx)}
              onCheckedChange={() => onToggle(idx)}
              aria-label={`Toggle row ${idx + 1}`}
              className="cursor-pointer"
            />
          </td>,
        ])
      : row
    if (!promptRows) return withCells
    return (
      <PromptRow
        key={idx}
        row={withCells as ReactElement<{ className?: string }>}
        rowIndex={idx}
        inPrompt={promptRows.has(idx)}
        note={promptNotes[idx] ?? ''}
        onSave={onSetPromptRow}
      />
    )
  })
  return <tbody>{augmented}</tbody>
}

const NO_TABLE_ROWS = { rows: [] as number[], notes: undefined }
const NO_NOTES: Record<number, string> = {}

/**
 * Text of the nearest heading (`## Title` or a bold-only `**Title**` line)
 * before `offset` in the markdown source. Used as the pinned table title.
 */
export function headingBefore(source: string, offset: number): string | null {
  const lines = source.slice(0, offset).split('\n')
  for (let i = lines.length - 1; i >= 0; i--) {
    const line = lines[i]?.trim() ?? ''
    const match =
      /^#{1,6}\s+(.+?)\s*#*$/.exec(line) ?? /^\*\*(.+)\*\*:?$/.exec(line)
    if (!match?.[1]) continue
    const text = match[1].replace(/[*_`]/g, '').replace(/:$/, '').trim()
    if (text) return text
  }
  return null
}

interface TableBlockProps {
  children: ReactNode
  tableOffset: number
  tableEndOffset: number | undefined
  recapRows?: number[]
  recapGroup?: string
}

function TableBlock({
  children,
  tableOffset,
  tableEndOffset,
  recapRows,
  recapGroup,
}: TableBlockProps) {
  const tableRef = useRef<HTMLTableElement>(null)
  const isMobile = useIsMobile()
  const [copiedFormat, setCopiedFormat] = useState<'markdown' | 'tsv' | null>(
    null
  )

  const {
    messageId,
    sessionId: ctxSessionId,
    tableKey: fixedTableKey,
    source,
  } = useContext(MarkdownTableContext)
  const tableKey =
    fixedTableKey ??
    (messageId
      ? `${messageId}:${tableOffset}${recapGroup ? ':' + recapGroup : ''}`
      : null)

  const storeSessionId = useChatStore(state => {
    if (state.activeWorktreeId) {
      return state.activeSessionIds[state.activeWorktreeId] ?? null
    }
    return null
  })
  const sessionId = ctxSessionId ?? storeSessionId
  const checkedRows = useChatStore(state =>
    sessionId &&
    tableKey &&
    !state.hiddenTableChecklists[sessionId]?.includes(tableKey)
      ? (state.tableCheckedRows[sessionId]?.[tableKey] ?? null)
      : null
  )
  const checklistEnabled = checkedRows !== null
  const canUseChecklist = Boolean(sessionId && tableKey)
  const promptTableRows = useChatStore(state =>
    sessionId && tableKey
      ? (state.pendingTextFiles[sessionId]?.find(
          tf => tf.tableRows?.tableKey === tableKey
        )?.tableRows ?? NO_TABLE_ROWS)
      : null
  )
  const promptRows = useMemo(
    () => (promptTableRows ? new Set(promptTableRows.rows) : null),
    [promptTableRows]
  )
  const isPinned = useChatStore(state =>
    sessionId && tableKey
      ? (state.pinnedTables[sessionId]?.some(p => p.key === tableKey) ?? false)
      : false
  )

  const handleCopy = useCallback((format: 'markdown' | 'tsv') => {
    if (!tableRef.current) return
    const data = extractTableData(tableRef.current)
    const text =
      format === 'markdown' ? tableToMarkdown(data) : tableToTsv(data)
    copyToClipboard(text)
    toast.success(
      format === 'markdown' ? 'Copied as Markdown' : 'Copied for spreadsheet'
    )
    setCopiedFormat(format)
    setTimeout(() => setCopiedFormat(null), 2000)
  }, [])

  const handleToggleChecklist = useCallback(() => {
    if (!sessionId || !tableKey) return
    const store = useChatStore.getState()
    const hidden = store.hiddenTableChecklists[sessionId]?.includes(tableKey)
    if (store.tableCheckedRows[sessionId]?.[tableKey] && !hidden) {
      store.disableTableChecklist(sessionId, tableKey)
    } else {
      store.enableTableChecklist(sessionId, tableKey)
    }
  }, [sessionId, tableKey])

  const handleTogglePin = useCallback(() => {
    if (!sessionId || !tableKey) return
    let fromSource =
      tableEndOffset !== undefined
        ? source.slice(tableOffset, tableEndOffset).trim()
        : ''
    if (recapRows && fromSource) {
      const [header, divider, ...rows] = fromSource.split('\n')
      fromSource = [header, divider, ...recapRows.map(i => rows[i])].join('\n')
    }
    const markdown =
      fromSource ||
      (tableRef.current
        ? tableToMarkdown(extractTableData(tableRef.current))
        : '')
    const title = headingBefore(source, tableOffset)
    useChatStore.getState().togglePinnedTable(sessionId, {
      key: tableKey,
      markdown,
      ...(title ? { title } : {}),
    })
  }, [sessionId, tableKey, source, tableOffset, tableEndOffset, recapRows])

  const handleSetPromptRow = useCallback(
    (rowIndex: number, note: string | null) => {
      if (!sessionId || !tableKey || !tableRef.current) return
      // Adding a row to the prompt also checks it in the table checklist,
      // even when checklist mode is off (the check shows once it is on).
      if (note !== null) {
        useChatStore.getState().checkTableRow(sessionId, tableKey, rowIndex)
      }
      void setTableRowInPrompt(
        sessionId,
        tableKey,
        rowIndex,
        extractTableData(tableRef.current),
        note
      )
    },
    [sessionId, tableKey]
  )

  const handleToggleRow = useCallback(
    (rowIndex: number) => {
      if (!sessionId || !tableKey) return
      useChatStore
        .getState()
        .toggleTableRowChecked(sessionId, tableKey, rowIndex)
    },
    [sessionId, tableKey]
  )

  const rowsCtxValue = useMemo(
    () => ({
      checkedRows,
      onToggle: handleToggleRow,
      promptRows,
      promptNotes: promptTableRows?.notes ?? NO_NOTES,
      onSetPromptRow: handleSetPromptRow,
    }),
    [
      checkedRows,
      handleToggleRow,
      promptRows,
      promptTableRows,
      handleSetPromptRow,
    ]
  )

  const btnClass =
    'opacity-50 hover:opacity-100 transition-opacity p-1.5 rounded-md hover:bg-background/80 text-muted-foreground hover:text-foreground cursor-pointer'
  const activeBtnClass =
    'opacity-100 transition-opacity p-1.5 rounded-md bg-background/80 text-foreground cursor-pointer'

  return (
    <div
      className="group/table my-5 scroll-mt-12 rounded-md"
      data-table-key={tableKey ?? undefined}
    >
      <div
        className={cn(
          'mb-2 flex items-center justify-end gap-0.5',
          // Touch screens have no hover, so keep the toolbar visible there.
          !isMobile &&
            'opacity-0 transition-opacity group-focus-within/table:opacity-100 group-hover/table:opacity-100'
        )}
      >
        {promptRows && (
          <span className="mr-auto text-xs text-muted-foreground">
            {isMobile ? 'Tap' : 'Click'} a row to add it to the prompt
          </span>
        )}
        {canUseChecklist && (
          <Tooltip>
            <TooltipTrigger asChild>
              <button
                type="button"
                onClick={handleTogglePin}
                className={isPinned ? activeBtnClass : btnClass}
                aria-label={isPinned ? 'Unpin table' : 'Pin table'}
                aria-pressed={isPinned}
              >
                <Thumbtack
                  className="size-4"
                  weight={isPinned ? 'Filled' : 'Outline'}
                />
              </button>
            </TooltipTrigger>
            <TooltipContent>
              {isPinned ? 'Unpin table' : 'Pin table'}
            </TooltipContent>
          </Tooltip>
        )}
        {canUseChecklist && (
          <Tooltip>
            <TooltipTrigger asChild>
              <button
                type="button"
                onClick={handleToggleChecklist}
                className={checklistEnabled ? activeBtnClass : btnClass}
                aria-label={
                  checklistEnabled ? 'Turn off checklist' : 'Toggle checklist'
                }
                aria-pressed={checklistEnabled}
              >
                <ListChecks className="size-4" />
              </button>
            </TooltipTrigger>
            <TooltipContent>
              {checklistEnabled ? 'Turn off checklist' : 'Toggle checklist'}
            </TooltipContent>
          </Tooltip>
        )}
        <Tooltip>
          <TooltipTrigger asChild>
            <button
              type="button"
              onClick={() => handleCopy('markdown')}
              aria-label="Copy as Markdown"
              className={btnClass}
            >
              {copiedFormat === 'markdown' ? (
                <Check className="size-4" />
              ) : (
                <MarkdownIcon className="size-4" />
              )}
            </button>
          </TooltipTrigger>
          <TooltipContent>Copy as Markdown</TooltipContent>
        </Tooltip>
        <Tooltip>
          <TooltipTrigger asChild>
            <button
              type="button"
              onClick={() => handleCopy('tsv')}
              aria-label="Copy for spreadsheet"
              className={btnClass}
            >
              {copiedFormat === 'tsv' ? (
                <Check className="size-4" />
              ) : (
                <Copy className="size-4" />
              )}
            </button>
          </TooltipTrigger>
          <TooltipContent>Copy for spreadsheet</TooltipContent>
        </Tooltip>
      </div>
      <div className="overflow-x-auto">
        <TableRowsContext.Provider value={rowsCtxValue}>
          <table
            ref={tableRef}
            className="min-w-full border-collapse text-sm"
            onPointerDown={event => {
              // Keep the response menu's long-press timer off media controls.
              if ((event.target as Element).closest(TABLE_MEDIA)) {
                event.stopPropagation()
              }
            }}
            onContextMenu={event => {
              // Leave native player menus intact and keep Copy image available.
              if ((event.target as Element).closest('video, audio')) {
                event.stopPropagation()
              }
            }}
          >
            {children}
          </table>
        </TableRowsContext.Provider>
      </div>
    </div>
  )
}

const components: Components = {
  // Headers - clear hierarchy with generous spacing
  h1: ({ children }) => (
    <div className="mt-6 mb-4 text-xl sm:text-3xl sm:mt-8 sm:mb-5 font-bold text-foreground first:mt-0">
      {children}
    </div>
  ),
  h2: ({ children }) => (
    <div className="mt-6 mb-3 text-lg sm:text-2xl sm:mt-8 sm:mb-4 font-bold text-foreground first:mt-0">
      {children}
    </div>
  ),
  h3: ({ children }) => (
    <div className="mt-5 mb-2 text-base sm:text-xl sm:mt-7 sm:mb-3 font-semibold text-foreground first:mt-0">
      {children}
    </div>
  ),
  h4: ({ children }) => (
    <div className="mt-4 mb-2 text-sm sm:text-lg sm:mt-6 sm:mb-2.5 font-semibold text-foreground first:mt-0">
      {children}
    </div>
  ),
  h5: ({ children }) => (
    <div className="mt-4 mb-1.5 text-sm sm:text-base sm:mt-5 sm:mb-2 font-medium text-foreground first:mt-0">
      {children}
    </div>
  ),
  h6: ({ children }) => (
    <div className="mt-3 mb-1 text-xs sm:text-sm sm:mt-4 sm:mb-1.5 font-medium text-muted-foreground first:mt-0">
      {children}
    </div>
  ),

  // Emphasis
  strong: ({ children }) => (
    <strong className="font-semibold">{children}</strong>
  ),
  em: ({ children }) => <em className="italic">{children}</em>,

  // Code - inline and blocks
  code: ({ children, className }) => {
    // Fenced code blocks have a className like "language-js"
    const isBlock = className?.startsWith('language-')
    if (isBlock) {
      return <code className={className}>{children}</code>
    }
    // Inline code. File paths open in the file viewer on click, and get
    // Open/Download items in the message context menu
    // (see MessageThreadContextMenu).
    const filePath =
      typeof children === 'string' ? extractFilePath(children) : null
    return (
      <code
        className={cn(
          'rounded-md bg-muted px-1.5 py-0.5 text-[0.875em]',
          filePath &&
            'underline decoration-dotted underline-offset-2 hover:text-foreground'
        )}
        data-file-path={filePath ?? undefined}
        {...(filePath && {
          role: 'button',
          tabIndex: 0,
          onClick: handleFilePathClick,
          onKeyDown: (event: React.KeyboardEvent<HTMLElement>) => {
            if (event.key !== 'Enter' && event.key !== ' ') return
            event.preventDefault()
            openFilePath(filePath)
          },
        })}
      >
        {children}
      </code>
    )
  },

  // Code blocks
  pre: ({ children }) => <CodeBlock>{children}</CodeBlock>,

  // Images
  img: MarkdownImage,

  // Links
  a: MarkdownLink,

  // Lists - generous spacing and indentation
  ul: ({ children, className, ...props }) => (
    <ul
      {...props}
      className={cn('my-4 pl-6 list-disc list-outside space-y-2', className)}
    >
      {children}
    </ul>
  ),
  // pl-8 (not pl-6): double-digit markers ("10.") need extra gutter width when
  // list-outside paints into padding; chat parents use overflow-x-hidden and
  // otherwise clip the tens digit to ".0", ".1" (issue #542). tool-call keeps
  // the same width for consistency.
  ol: ({ children, className, ...props }) => (
    <ol
      {...props}
      className={cn('my-4 pl-8 list-decimal list-outside space-y-2', className)}
    >
      {children}
    </ol>
  ),
  li: ({ children, className, ...props }) => (
    <li {...props} className={cn('leading-relaxed', className)}>
      {children}
    </li>
  ),

  // Blockquotes - more prominent
  blockquote: ({ children }) => (
    <blockquote className="my-5 border-l-2 border-muted-foreground/40 pl-4 py-1 italic">
      {children}
    </blockquote>
  ),

  // Paragraphs - more breathing room. whitespace-pre-wrap keeps single spaces
  // visible if a stream left odd mid-token spacing; ligatures off avoids fonts
  // visually merging fragments (Grok ACP emits many tiny word pieces).
  p: ({ children }) => (
    <p className="my-3 leading-relaxed first:mt-0 last:mb-0 whitespace-pre-wrap [font-variant-ligatures:none]">
      {children}
    </p>
  ),

  // Task list checkboxes (from remark-gfm) → shadcn Checkbox for theme-aware styling
  input: ({ type, checked, ...props }) => {
    if (type === 'checkbox') {
      return (
        <span className="inline-flex h-[1lh] shrink-0 items-center align-top">
          <Checkbox
            checked={!!checked}
            tabIndex={-1}
            aria-readonly
            className="pointer-events-none"
          />
        </span>
      )
    }
    return <input type={type} checked={checked} {...props} />
  },

  // Tables
  table: ({ children, node }) => {
    const offset = node?.position?.start?.offset ?? 0
    return (
      <TableBlock
        recapRows={node?.properties.recapRows as number[] | undefined}
        recapGroup={node?.properties.recapGroup as string | undefined}
        tableOffset={offset}
        tableEndOffset={node?.position?.end?.offset}
      >
        {children}
      </TableBlock>
    )
  },
  thead: ({ children }) => (
    <ChecklistAwareThead>{children}</ChecklistAwareThead>
  ),
  tbody: ({ children }) => (
    <ChecklistAwareTbody>{children}</ChecklistAwareTbody>
  ),
  // Spread props so PromptRow can add its click handler and row classes.
  // eslint-disable-next-line @typescript-eslint/no-unused-vars
  tr: ({ children, className, node, ...props }) => (
    <tr {...props} className={cn('border-b border-border/20', className)}>
      {children}
    </tr>
  ),
  th: ({ children }) => (
    <th className="px-4 py-2.5 text-left font-semibold">{children}</th>
  ),
  td: ({ children }) => <td className="px-4 py-2.5">{children}</td>,
}

const streamingComponents: Components = {
  ...components,
  // whitespace-pre-wrap keeps mid-stream spaces visible under rapid reparse
  // (Grok emits many tiny word fragments per frame). Ligatures off avoids
  // fonts collapsing adjacent tokens visually while text is still settling.
  p: ({ children }) => (
    <p className="my-0 leading-relaxed first:mt-0 last:mb-0 whitespace-pre-wrap [font-variant-ligatures:none]">
      {children}
    </p>
  ),
}

const toolCallComponents: Components = {
  ...components,
  ol: ({ children, className, ...props }) => (
    <ol
      {...props}
      className={cn('my-4 pl-8 list-decimal list-outside space-y-2', className)}
    >
      {children}
    </ol>
  ),
}

const toolCallStreamingComponents: Components = {
  ...toolCallComponents,
  p: ({ children }) => (
    <p className="my-0 leading-relaxed first:mt-0 last:mb-0 whitespace-pre-wrap [font-variant-ligatures:none]">
      {children}
    </p>
  ),
}

const compactComponents: Components = {
  ...components,
  h1: ({ children }) => (
    <div className="mt-6 mb-4 text-base md:text-3xl md:mt-8 md:mb-5 font-bold text-foreground first:mt-0">
      {children}
    </div>
  ),
  h2: ({ children }) => (
    <div className="mt-6 mb-3 text-sm md:text-2xl md:mt-8 md:mb-4 font-bold text-foreground first:mt-0">
      {children}
    </div>
  ),
  h3: ({ children }) => (
    <div className="mt-5 mb-2 text-sm md:text-xl md:mt-7 md:mb-3 font-semibold text-foreground first:mt-0">
      {children}
    </div>
  ),
  h4: ({ children }) => (
    <div className="mt-4 mb-2 text-xs md:text-lg md:mt-6 md:mb-2.5 font-semibold text-foreground first:mt-0">
      {children}
    </div>
  ),
  h5: ({ children }) => (
    <div className="mt-4 mb-1.5 text-xs md:text-base md:mt-5 md:mb-2 font-medium text-foreground first:mt-0">
      {children}
    </div>
  ),
  h6: ({ children }) => (
    <div className="mt-3 mb-1 text-xs md:text-sm md:mt-4 md:mb-1.5 font-medium text-muted-foreground first:mt-0">
      {children}
    </div>
  ),
}

// Module-level plugin arrays keep references stable across renders.
// remarkFixInterruptedLists runs after GFM so task lists are already parsed,
// then nests orphan sibling ULs under the preceding OL item (issue #200).
const remarkPlugins = [
  remarkGfm,
  remarkFixInterruptedLists,
  remarkLinkInlineCodeUrls,
]
// rehype-raw re-parses the full accumulated text as HTML on every render —
// the dominant per-frame cost while streaming — so streaming mode skips it
// and only completed (non-streaming) renders apply it.
// Raw HTML in replies is untrusted (prompt injection): sanitize it after
// parsing. GitHub's schema, minus `<source>`: its `srcset` would load a
// remote image without the click that `MarkdownImage` asks for.
const sanitizeSchema = {
  ...defaultSchema,
  tagNames: (defaultSchema.tagNames ?? []).filter(tag => tag !== 'source'),
}
const safePlugins: ReactMarkdownOptions['rehypePlugins'] = [
  rehypeRaw,
  [rehypeSanitize, sanitizeSchema],
]
const rehypePlugins: ReactMarkdownOptions['rehypePlugins'] = [
  ...safePlugins,
  rehypeRecap,
]
const recapBodyPlugins: ReactMarkdownOptions['rehypePlugins'] = [
  ...safePlugins,
  [rehypeRecap, { bodyOnly: true }],
]

/**
 * Memoized markdown renderer to prevent expensive re-parsing
 * ReactMarkdown is expensive, so we avoid re-renders when content hasn't changed
 */
const Markdown = memo(function Markdown({
  children,
  streaming = false,
  className,
  variant = 'chat',
  messageId,
  sessionId,
  compact = false,
  recapBody = false,
  tableKey,
}: MarkdownProps) {
  // Apply remend preprocessing for streaming content to auto-close incomplete
  // markdown. remend strips a single trailing space (incomplete-markdown
  // heuristic) — restore it so space-bearing stream tails don't disappear
  // mid-token when the next delta is delayed.
  const content = streaming
    ? (() => {
        const hadTrailingSpace =
          children.endsWith(' ') && !children.endsWith('  ')
        const repaired = remend(children)
        return hadTrailingSpace && !repaired.endsWith(' ')
          ? `${repaired} `
          : repaired
      })()
    : children

  const contextValue = useMemo(
    () => ({
      messageId: messageId ?? null,
      sessionId: sessionId ?? null,
      tableKey: tableKey ?? null,
      source: content,
    }),
    [messageId, sessionId, tableKey, content]
  )

  const componentsToUse = streaming
    ? variant === 'tool-call'
      ? toolCallStreamingComponents
      : streamingComponents
    : compact
      ? compactComponents
      : variant === 'tool-call'
        ? toolCallComponents
        : components

  return (
    <div
      className={cn('markdown leading-relaxed break-words', className)}
      data-streaming={streaming || undefined}
    >
      <MarkdownStreamingContext.Provider value={streaming}>
        <MarkdownTableContext.Provider value={contextValue}>
          <ReactMarkdown
            components={componentsToUse}
            remarkPlugins={remarkPlugins}
            rehypePlugins={
              streaming
                ? undefined
                : recapBody
                  ? recapBodyPlugins
                  : rehypePlugins
            }
          >
            {content}
          </ReactMarkdown>
        </MarkdownTableContext.Provider>
      </MarkdownStreamingContext.Provider>
    </div>
  )
})

export { Markdown }
