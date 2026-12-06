import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import * as preferences from './preferences'

/**
 * The Go backend's default prompts, keyed by snake_case name
 * (DefaultInvestigatePRPrompt is "investigate_pr"). Written by
 * `go test ./internal/preferences/ -run TestDefaultPromptsFixtureIsCurrent -update`;
 * that Go test fails while the file is stale.
 */
const GO_PROMPTS: Record<string, string> = JSON.parse(
  readFileSync(
    `${process.cwd()}/internal/preferences/testdata/default_prompts.json`,
    'utf8'
  )
)

/** TypeScript defaults with no Go counterpart, and why. */
const FRONTEND_ONLY_PROMPTS: Record<string, string> = {
  DEFAULT_PRE_RELEASE_REVIEW_PROMPT:
    'the frontend sends the text; the backend stores only an override',
}

const exportName = (key: string) => `DEFAULT_${key.toUpperCase()}_PROMPT`
const tsPrompts = preferences as unknown as Record<string, unknown>

describe('shared magic prompt defaults', () => {
  it('reads the Go prompt fixture', () => {
    expect(Object.keys(GO_PROMPTS).length).toBeGreaterThan(15)
  })

  it.each(Object.keys(GO_PROMPTS))(
    'keeps %s identical in Go and TypeScript',
    key => {
      expect(tsPrompts[exportName(key)]).toBe(GO_PROMPTS[key])
    }
  )

  it('has a Go default for every TypeScript default prompt', () => {
    const goExports = new Set(Object.keys(GO_PROMPTS).map(exportName))
    const unmatched = Object.keys(tsPrompts).filter(
      name =>
        /^DEFAULT_[A-Z0-9_]+_PROMPT$/.test(name) &&
        !goExports.has(name) &&
        !(name in FRONTEND_ONLY_PROMPTS)
    )
    expect(unmatched).toEqual([])
    expect(
      Object.keys(FRONTEND_ONLY_PROMPTS).filter(
        name => goExports.has(name) || !(name in tsPrompts)
      )
    ).toEqual([])
  })
})
