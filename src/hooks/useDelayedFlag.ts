import { useEffect, useState } from 'react'

/**
 * Returns true only after `flag` has stayed true for `delayMs`, and false as
 * soon as `flag` turns false. Use it to keep short busy states from flashing.
 */
export function useDelayedFlag(flag: boolean, delayMs: number): boolean {
  const [elapsed, setElapsed] = useState(false)

  useEffect(() => {
    if (!flag) return
    const timer = setTimeout(() => setElapsed(true), delayMs)
    return () => {
      clearTimeout(timer)
      setElapsed(false)
    }
  }, [flag, delayMs])

  return flag && elapsed
}
