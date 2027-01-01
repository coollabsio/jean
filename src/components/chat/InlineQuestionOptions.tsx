import { useState } from 'react'
import { Button } from '@/components/ui/button'
import {
  inlineQuestionsAnswer,
  togglePick,
  type InlineQuestion,
} from './inline-question-utils'
import { PickPanel, QuestionRows } from './QuestionRows'

/**
 * Numbered questions that the assistant asked as text, with their options as
 * rows of a panel. One single-choice question: a click sends "N. option" as the next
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
    <PickPanel
      title={questions.length === 1 ? 'Question' : 'Questions'}
      hint={sendOnClick ? 'A click sends the answer' : undefined}
    >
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
      {!sendOnClick && (
        <div className="flex justify-end px-4 py-2.5">
          <Button
            size="sm"
            disabled={disabled || !anyPick}
            onClick={() => onSend(inlineQuestionsAnswer(questions, picks))}
          >
            Accept
          </Button>
        </div>
      )}
    </PickPanel>
  )
}
