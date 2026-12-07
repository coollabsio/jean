import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { KiroIcon } from './KiroIcon'

describe('KiroIcon', () => {
  it('renders the Kiro hexagonal bolt mark', () => {
    render(<KiroIcon data-testid="kiro-icon" />)

    const icon = screen.getByTestId('kiro-icon')
    const paths = icon.querySelectorAll('path')

    expect(icon).toHaveAttribute('viewBox', '0 0 24 24')
    expect(paths).toHaveLength(2)
    expect(paths[0]).toHaveAttribute('fill', 'currentColor')
    expect(paths[0]).toHaveAttribute('fill-opacity', '0.2')
    expect(paths[0]).toHaveAttribute(
      'd',
      'M12 2 L21 7 V17 L12 22 L3 17 V7 Z'
    )
    expect(paths[1]).toHaveAttribute('fill', 'currentColor')
    expect(paths[1]).toHaveAttribute(
      'd',
      'M13 6 L8 13 H11.5 L10.5 18 L15.5 11 H12 L13 6 Z'
    )
  })
})
