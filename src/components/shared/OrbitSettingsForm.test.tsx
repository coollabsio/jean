import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { OrbitSettingsForm } from './OrbitSettingsForm'

const saved = { apiToken: '', baseUrl: 'https://orbit.example.com' }

function renderForm(onSave = vi.fn().mockResolvedValue(undefined)) {
  render(<OrbitSettingsForm saved={saved} isSaving={false} onSave={onSave} />)
  return onSave
}

describe('OrbitSettingsForm', () => {
  it('saves only changed fields so a redacted API token is not cleared', async () => {
    const onSave = renderForm()

    fireEvent.change(screen.getByLabelText('Orbit instance URL'), {
      target: { value: '  https://orbit.acme.dev ' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith({
        baseUrl: 'https://orbit.acme.dev',
      })
    )
  })

  it('rejects an instance URL that is not http or https', () => {
    const onSave = renderForm()

    fireEvent.change(screen.getByLabelText('Orbit instance URL'), {
      target: { value: 'ftp://orbit.example.com' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))

    expect(onSave).not.toHaveBeenCalled()
  })
})
