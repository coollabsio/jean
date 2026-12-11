import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { CopilotIcon } from './CopilotIcon'

describe('CopilotIcon', () => {
  it('renders a monochrome mark that follows the text color', () => {
    render(<CopilotIcon data-testid="copilot-icon" size={16} />)

    const icon = screen.getByTestId('copilot-icon')
    const paths = Array.from(icon.querySelectorAll('path'))

    expect(icon).toHaveAttribute('viewBox', '0 0 24 24')
    expect(icon).toHaveAttribute('width', '16')
    expect(icon).toHaveAccessibleName('GitHub Copilot')
    expect(paths.length).toBeGreaterThan(0)
    for (const path of paths) {
      for (const attr of ['fill', 'stroke']) {
        const value = path.getAttribute(attr)
        if (value !== null) expect(['currentColor', 'none']).toContain(value)
      }
    }
  })
})
