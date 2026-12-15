import { describe, expect, it } from 'vitest'
import {
  DESKTOP_ACTIVITY_INTERVAL_MS,
  shouldReportActivity,
} from './desktop-activity'

describe('shouldReportActivity', () => {
  it('reports the first input', () => {
    expect(shouldReportActivity(1_000, null)).toBe(true)
  })

  it('reports at most once per interval', () => {
    const last = 10_000
    expect(
      shouldReportActivity(last + DESKTOP_ACTIVITY_INTERVAL_MS - 1, last)
    ).toBe(false)
    expect(
      shouldReportActivity(last + DESKTOP_ACTIVITY_INTERVAL_MS, last)
    ).toBe(true)
  })
})
