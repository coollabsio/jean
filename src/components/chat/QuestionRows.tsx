import { Check, Minus } from '@/components/icons/reicon'
import { cn } from '@/lib/utils'
import type { InlineQuestion } from './inline-question-utils'

/** The box around the questions and the parallel work below a message */
export const ANSWER_CARD_CLASS = 'w-full rounded-md bg-muted/60 py-1.5 text-sm'

export const ANSWER_ROW_CLASS =
  'flex w-full min-w-0 items-start gap-2.5 rounded-sm px-3.5 py-1.5 text-left transition-colors enabled:cursor-pointer enabled:hover:bg-muted focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-ring disabled:cursor-default disabled:opacity-60'

/** The check box of a row. Round when only one row can be picked. */
export function PickMark({
  picked,
  round = false,
}: {
  picked: boolean | 'mixed'
  round?: boolean
}) {
  const Icon = picked === 'mixed' ? Minus : Check
  return (
    <span
      aria-hidden
      className={cn(
        'mt-0.5 flex size-4 shrink-0 items-center justify-center border',
        round ? 'rounded-full' : 'rounded-[4px]',
        picked
          ? 'border-primary bg-primary text-primary-foreground'
          : 'border-muted-foreground'
      )}
    >
      {picked && <Icon className="size-3" />}
    </span>
  )
}

/** Questions with one row per option. */
export function QuestionRows({
  questions,
  picks,
  numbered = false,
  disabled,
  onPick,
}: {
  questions: InlineQuestion[]
  picks: number[][]
  /** A click sends the option, so the rows show numbers and no check box */
  numbered?: boolean
  disabled: boolean
  onPick: (questionIndex: number, optionIndex: number) => void
}) {
  return questions.map((q, questionIndex) => (
    <div
      key={`${questionIndex}-${q.question}`}
      role="group"
      aria-label={q.question}
      className="not-first:mt-2"
    >
      <p className="px-3.5 pt-1.5 pb-1.5 text-base font-semibold text-foreground">
        {q.question}
        {q.multiple && (
          <span className="ml-1.5 text-xs font-normal text-muted-foreground">
            pick one or more
          </span>
        )}
      </p>
      {q.options.map((option, index) => {
        const picked = picks[questionIndex]?.includes(index) ?? false
        return (
          <button
            key={option}
            type="button"
            disabled={disabled}
            aria-pressed={numbered ? undefined : picked}
            onClick={() => onPick(questionIndex, index)}
            className={ANSWER_ROW_CLASS}
          >
            {numbered ? (
              <span className="w-4 shrink-0 tabular-nums text-muted-foreground">
                {index + 1}.
              </span>
            ) : (
              <PickMark picked={picked} round={!q.multiple} />
            )}
            <span className="min-w-0 flex-1 break-words text-foreground/80">
              {option}
            </span>
          </button>
        )
      })}
    </div>
  ))
}
