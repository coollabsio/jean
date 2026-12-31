import { describe, expect, it } from 'vitest'
import { withCloseSessionStep } from './close-session-prompt'

describe('withCloseSessionStep', () => {
  it('asks the agent to close the session through Jean MCP', () => {
    const prompt = withCloseSessionStep('Do the task.', 's-1')

    expect(prompt.startsWith('Do the task. ')).toBe(true)
    expect(prompt).toContain('`delete_session`')
    expect(prompt).toContain('sessionId: "s-1"')
    expect(prompt).not.toContain('\n')
  })

  it('asks the agent to close the sub-sessions before the session', () => {
    const prompt = withCloseSessionStep('Do the task.', 'server-1:s-1')

    const subSessions = prompt.indexOf('delegatedBy.origin_session_id` "s-1"')
    expect(subSessions).toBeGreaterThan(-1)
    expect(prompt.indexOf('sessionId: "s-1"')).toBeGreaterThan(subSessions)
  })

  it('sends the raw session id for a session on a remote server', () => {
    const prompt = withCloseSessionStep(
      'Do the task.',
      'server-1:568a23a5-b00c-4460-9965-65cf095b4382'
    )

    expect(prompt).toContain(
      'sessionId: "568a23a5-b00c-4460-9965-65cf095b4382"'
    )
    expect(prompt).not.toContain('server-1')
  })

  it('keeps the prompt without a session id', () => {
    expect(withCloseSessionStep('Do the task.', null)).toBe('Do the task.')
  })
})
