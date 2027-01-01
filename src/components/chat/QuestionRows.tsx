import { cn } from '@/lib/utils'
import { splitOption, splitQuestion } from './inline-question-utils'
import type { InlineQuestion } from './inline-question-utils'

/** A box that the user picks. The highlight is the only mark of a pick. */
export const pickCardClass = (picked: boolean) =>
  cn(
    'rounded-md border transition-colors',
    picked
      ? 'border-primary/60 bg-primary/10 has-enabled:hover:bg-primary/15'
      : 'border-border/60 has-enabled:hover:bg-muted/60'
  )

/** The button that fills a `pickCardClass` box */
export const PICK_BUTTON_CLASS =
  'flex w-full min-w-0 items-start gap-2.5 rounded-md px-3 py-2 text-left enabled:cursor-pointer focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-ring disabled:cursor-default disabled:opacity-60'

/** Questions with one box per option. */
export function QuestionRows({
  questions,
  picks,
  numbered = false,
  disabled,
  onPick,
}: {
  questions: InlineQuestion[]
  picks: number[][]
  /** A click sends the option, so the boxes show numbers and are not picked */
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
        className="@container w-full text-sm"
      >
        <p className="font-semibold text-foreground">
          {title}
          {q.multiple && (
            <span className="ml-1.5 text-xs font-normal text-muted-foreground">
              pick one or more
            </span>
          )}
        </p>
        {detail && <p className="text-muted-foreground">{detail}</p>}
        <div className="mt-2 grid gap-1.5 @2xl:grid-cols-2">
          {q.options.map((option, index) => {
            const picked = picks[questionIndex]?.includes(index) ?? false
            const { label, recommended } = splitOption(option)
            return (
              <div key={option} className={cn('flex', pickCardClass(picked))}>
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
                  <span
                    className={cn(
                      'min-w-0 flex-1 break-words',
                      picked ? 'text-foreground' : 'text-foreground/80'
                    )}
                  >
                    {label}
                    {recommended && (
                      <span className="block text-xs text-primary">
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
