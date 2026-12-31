import type { ReactNode } from 'react'
import { Switch } from '@/components/ui/switch'
import type { MagicPromptOptions } from '@/types/preferences'

interface InvestigateIssueOptionsProps {
  options: MagicPromptOptions
  onChange: (options: MagicPromptOptions) => void
  /** Project mode: where the value comes from, with a reset action. */
  renderHint: (key: keyof MagicPromptOptions, label: string) => ReactNode
}

/** Optional steps that Jean adds to the end of the investigate issue prompt. */
export function InvestigateIssueOptions({
  options,
  onChange,
  renderHint,
}: InvestigateIssueOptionsProps) {
  const opensPr = options.investigate_issue_open_pr === 'on'
  const toggle = (key: keyof MagicPromptOptions) => (checked: boolean) =>
    onChange({ ...options, [key]: checked ? 'on' : 'off' })

  return (
    <div className="flex flex-col gap-2">
      <label className="flex items-center gap-2 text-xs">
        <Switch
          checked={opensPr}
          onCheckedChange={toggle('investigate_issue_open_pr')}
        />
        Open a pull request when the fix is done
      </label>
      {renderHint('investigate_issue_open_pr', 'open pull request')}
      <label className="flex items-center gap-2 text-xs has-disabled:opacity-60">
        <Switch
          checked={
            opensPr && options.investigate_issue_coderabbit_review === 'on'
          }
          disabled={!opensPr}
          onCheckedChange={toggle('investigate_issue_coderabbit_review')}
        />
        Request a CodeRabbit review on the pull request
      </label>
      {renderHint('investigate_issue_coderabbit_review', 'CodeRabbit review')}
    </div>
  )
}
