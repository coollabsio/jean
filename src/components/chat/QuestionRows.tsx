import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'
import { splitOption, splitQuestion } from './inline-question-utils'
import type { InlineQuestion } from './inline-question-utils'

/**
 * The panel for everything the user can pick below a message. Its own surface
 * keeps it apart from the text of the chat.
 */
export function PickPanel({
  title,
  children,
}: {
  /** For screen readers only */
  title: string
  children: ReactNode
}) {
  return (
    <section
      aria-label={title}
      className="mt-3 w-full overflow-hidden rounded-lg border border-border bg-card text-sm dark:bg-[color-mix(in_oklab,var(--background),white_4%)]"
    >
      {children}
    </section>
  )
}

/** A heading with its rows in a `PickPanel` */
export const PICK_GROUP_CLASS = 'border-b border-border/40 last:border-b-0'

/** The rows of a `PICK_GROUP_CLASS` group */
export const PICK_LIST_CLASS =
  'divide-y divide-border/40 border-t border-border/40'

/** A row that the user picks. The highlight is the only mark of a pick. */
export const pickRowClass = (picked: boolean) =>
  cn(
    'relative transition-colors',
    picked
      ? 'bg-primary/10 before:absolute before:-top-px before:bottom-0 before:left-0 before:w-0.5 before:bg-primary has-enabled:hover:bg-primary/15'
      : 'has-enabled:hover:bg-muted/60'
  )

/** The button that fills a `pickRowClass` row, indented below its heading */
export const PICK_BUTTON_CLASS =
  'flex w-full min-w-0 items-start gap-2.5 py-2 pr-4 pl-8 text-left enabled:cursor-pointer focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-ring disabled:cursor-default disabled:opacity-60'

/** Questions with one row per option, for a `PickPanel`. */
export function QuestionRows({
  questions,
  picks,
  numbered = false,
  disabled,
  onPick,
}: {
  questions: InlineQuestion[]
  picks: number[][]
  /** A click sends the option, so the rows show numbers and are not picked */
  numbered?: boolean
  disabled: boolean
  onPick: (questionIndex: number, optionIndex: number) => void
}) {
  return questions.map((q, questionIndex) => {
    const { title, detail } = splitQuestion(q.question)
    return (
      <div
        key={`${questionIndex}-${q.question}`}
        role="group"
        aria-label={q.question}
        className={PICK_GROUP_CLASS}
      >
        <div className="px-4 pt-3 pb-2">
          <p className="font-semibold text-foreground">
            {title}
            {q.multiple && (
              <span className="ml-1.5 text-xs font-normal text-muted-foreground">
                pick one or more
              </span>
            )}
          </p>
          {detail && <p className="text-muted-foreground">{detail}</p>}
        </div>
        <div className={PICK_LIST_CLASS}>
          {q.options.map((option, index) => {
            const picked = picks[questionIndex]?.includes(index) ?? false
            const { label, recommended } = splitOption(option)
            return (
              <div key={option} className={pickRowClass(picked)}>
                <button
                  type="button"
                  disabled={disabled}
                  aria-pressed={numbered ? undefined : picked}
                  onClick={() => onPick(questionIndex, index)}
                  className={PICK_BUTTON_CLASS}
                >
                  {numbered && (
                    <span className="shrink-0 tabular-nums text-muted-foreground">
                      {index + 1}.
                    </span>
                  )}
                  <span className="flex min-w-0 flex-1 items-baseline gap-3">
                    <span
                      className={cn(
                        'min-w-0 flex-1 break-words',
                        picked ? 'text-foreground' : 'text-foreground/80'
                      )}
                    >
                      {label}
                    </span>
                    {recommended && (
                      <span className="shrink-0 text-xs text-primary">
                        Recommended
                      </span>
                    )}
                  </span>
                </button>
              </div>
            )
          })}
        </div>
      </div>
    )
  })
}
