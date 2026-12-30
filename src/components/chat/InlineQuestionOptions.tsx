import { useState } from 'react'
import { Button } from '@/components/ui/button'
import {
  inlineQuestionsAnswer,
  togglePick,
  type InlineQuestion,
} from './inline-question-utils'
import { ANSWER_CARD_CLASS, QuestionRows } from './QuestionRows'

/**
 * Numbered questions that the assistant asked as text, with their options as
 * rows. One single-choice question: a click sends "N. option" as the next
 * user message. Otherwise the user picks options and sends them with Accept.
 * Accept needs one pick; questions without a pick are skipped.
 * With parallel work in the same message, ParallelPlanCard shows them instead.
 */
export function InlineQuestionOptions({
  questions,
  disabled,
  onSend,
}: {
  questions: InlineQuestion[]
  disabled: boolean
  onSend: (text: string) => void
}) {
  const [picks, setPicks] = useState<number[][]>([])
  const sendOnClick = questions.length === 1 && !questions[0]?.multiple
  // Questions without a pick are sent as not answered
  const anyPick = picks.some(selected => selected.length > 0)

  return (
    <section
      aria-label="Question"
      className="mt-3 flex w-full flex-col items-start gap-2.5"
    >
      <div className={ANSWER_CARD_CLASS}>
        <QuestionRows
          questions={questions}
          picks={picks}
          numbered={sendOnClick}
          disabled={disabled}
          onPick={(questionIndex, optionIndex) =>
            sendOnClick
              ? onSend(inlineQuestionsAnswer(questions, [[optionIndex]]))
              : setPicks(current =>
                  togglePick(questions, current, questionIndex, optionIndex)
                )
          }
        />
      </div>
      {!sendOnClick && (
        <Button
          size="sm"
          disabled={disabled || !anyPick}
          onClick={() => onSend(inlineQuestionsAnswer(questions, picks))}
        >
          Accept
        </Button>
      )}
    </section>
  )
}
