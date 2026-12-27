import { act, fireEvent, render, screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'

import { AudioSettings } from '../AudioSettings'
import { VoiceControls } from '../VoiceControls'

const state = { micEnabled: false, disabled: false, deaf: false, hold: false, isMutedByOwner: false }

it('changes the icon, pressed state and action hint only when the microphone state changes', () => {
  const onToggleMic = vi.fn()
  const { rerender } = render(<VoiceControls {...state} onToggleMic={onToggleMic} />)
  const button = screen.getByRole('button', { name: 'Microphone', pressed: false })
  const off = button.querySelector('svg')?.innerHTML
  expect(off).toBeTruthy()
  expect(button.getAttribute('aria-keyshortcuts')).toBe('M')
  fireEvent.focus(button)
  expect(screen.getByRole('tooltip').textContent).toContain('Unmute microphone')
  fireEvent.click(button)
  expect(onToggleMic).toHaveBeenCalledOnce()
  expect(button.getAttribute('aria-pressed')).toBe('false')
  rerender(<VoiceControls {...state} micEnabled onToggleMic={onToggleMic} />)
  expect(button.getAttribute('aria-pressed')).toBe('true')
  expect(button.querySelector('svg')?.innerHTML).not.toBe(off)
  fireEvent.mouseEnter(button)
  expect(screen.getByRole('tooltip').textContent).toContain('Mute microphone')
})

it.each([
  { props: { isMutedByOwner: true }, hint: 'Microphone muted by host' },
  { props: { deaf: true }, hint: 'Enable voices to use the microphone' },
  { props: { disabled: true }, hint: 'Microphone unavailable while disconnected' },
  { props: { hold: true, micEnabled: true }, hint: 'Microphone in push-to-talk mode' },
])('explains a disabled toggle with "$hint" and hides its shortcut', ({ props, hint }) => {
  const onToggleMic = vi.fn()
  render(<VoiceControls {...state} {...props} onToggleMic={onToggleMic} />)
  const button = screen.getByRole('button', { name: hint, pressed: !!props.micEnabled })
  expect(button.matches(':disabled')).toBe(true)
  expect(button.hasAttribute('aria-keyshortcuts')).toBe(false)
  fireEvent.pointerEnter(button)
  expect(screen.getByRole('tooltip').textContent).toBe(hint)
  fireEvent.pointerLeave(button)
  expect(screen.queryByRole('tooltip')).toBeNull()
  fireEvent.click(button)
  expect(onToggleMic).not.toHaveBeenCalled()
})

it('allows live device changes, locks processing while live and tests only the chosen input on request', async () => {
  const props = {
    micEnabled: false,
    disabled: false,
    devicesLoading: false,
    deviceId: 'default',
    inputDevices: ['default', 'headset'].map((deviceId) => ({
      deviceId,
      label: deviceId,
      kind: 'audioinput' as const,
    })),
    noiseSuppression: true,
    echoCancellation: false,
    onNoiseSuppressionChange: vi.fn(),
    onEchoCancellationChange: vi.fn(),
    onDeviceChange: vi.fn(),
  }
  let grant!: (stream: MediaStream) => void
  const getUserMedia = vi.fn(
    () =>
      new Promise<MediaStream>((resolve) => {
        grant = resolve
      })
  )
  const stop = vi.fn()
  vi.stubGlobal('navigator', { mediaDevices: { getUserMedia } })
  try {
    const { rerender } = render(<AudioSettings {...props} />)
    const click = (name: string) => fireEvent.click(screen.getByRole('button', { name }))
    click('Audio')
    const noise = screen.getByLabelText('Noise suppression')
    const echo = screen.getByLabelText('Echo cancellation')
    fireEvent.click(noise)
    fireEvent.click(echo)
    expect(props.onNoiseSuppressionChange).toHaveBeenCalledWith(false)
    expect(props.onEchoCancellationChange).toHaveBeenCalledWith(true)
    rerender(<AudioSettings {...props} micEnabled />)
    expect(noise.matches(':disabled')).toBe(true)
    expect(echo.matches(':disabled')).toBe(true)
    const input = screen.getByRole('combobox', { name: 'Microphone' })
    expect(input.matches(':disabled')).toBe(false)
    fireEvent.change(input, { target: { value: 'headset' } })
    expect(props.onDeviceChange).toHaveBeenCalledWith('headset')
    rerender(<AudioSettings {...props} deviceId="headset" />)
    expect(getUserMedia).not.toHaveBeenCalled()
    click('Test microphone')
    expect(getUserMedia).toHaveBeenCalledWith({ audio: { deviceId: { exact: 'headset' } } })
    click('Cancel')
    await act(async () => grant({ getTracks: () => [{ stop }] } as unknown as MediaStream))
    expect(stop).toHaveBeenCalledOnce()
  } finally {
    vi.unstubAllGlobals()
  }
})
