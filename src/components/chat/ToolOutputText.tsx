import { createContext, useContext, useState } from 'react'
import { toast } from 'sonner'
import { invoke } from '@/lib/transport'
import type { ToolCall } from '@/types/chat'

/** The session whose transcript renders the tool rows below it. A history
 *  load sends previews of long outputs; the row loads the rest from it. */
export const ToolOutputSessionContext = createContext<string | null>(null)

function formatSize(bytes: number): string {
  return bytes < 1024 * 1024
    ? `${Math.ceil(bytes / 1024)} KB`
    : `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

/**
 * A tool output in a `<pre>`. When the output is a preview
 * (`full_output_length`), a button under it loads the full output.
 */
export function ToolOutputText({
  toolCall,
  output,
  className,
}: {
  toolCall: ToolCall
  /** The text to show, e.g. the trimmed output. */
  output: string
  className?: string
}) {
  const sessionId = useContext(ToolOutputSessionContext)
  const [full, setFull] = useState<string | null>(null)
  const [loading, setLoading] = useState(false)
  const fullLength = toolCall.full_output_length
  const canLoad = fullLength != null && full === null && !!sessionId

  const loadFull = async () => {
    if (!sessionId || loading) return
    setLoading(true)
    try {
      setFull(
        await invoke<string>('get_tool_call_output', {
          sessionId,
          toolCallId: toolCall.id,
        })
      )
    } catch (error) {
      toast.error(`Could not load the full output: ${error}`)
    } finally {
      setLoading(false)
    }
  }

  return (
    <>
      <pre className={className}>{full?.trim() ?? output}</pre>
      {canLoad && (
        <button
          type="button"
          className="mt-1 text-[length:calc(var(--chat-font-size)*0.6875)] text-muted-foreground underline-offset-2 hover:text-foreground hover:underline disabled:opacity-60"
          disabled={loading}
          onClick={() => void loadFull()}
        >
          {loading
            ? 'Loading full output…'
            : `Show full output (${formatSize(fullLength)})`}
        </button>
      )}
    </>
  )
}
