import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { usePreferences } from '../../stores/preferences'
import { initListening } from '../../stores/listening'
import { IconButton } from '../IconButton'
import { DeafenButton } from '../VoiceControls'

afterEach(() => {
  usePreferences.setState(usePreferences.getInitialState())
  initListening()
  Reflect.deleteProperty(document, 'fullscreenElement')
})

it('provides a name without hover and dismisses hints on click, Escape and blur', () => {
  const onClick = vi.fn()
  render(<IconButton icon="settings" label="Settings" onClick={onClick} />)
  const button = screen.getByRole('button', { name: 'Settings' })
  expect(button.querySelector('svg')?.getAttribute('aria-hidden')).toBe('true')
  expect(screen.queryByRole('tooltip')).toBeNull()
  fireEvent.mouseEnter(button)
  expect(screen.getByRole('tooltip').textContent).toBe('Settings')
  fireEvent.mouseLeave(button)
  expect(screen.queryByRole('tooltip')).toBeNull()
  fireEvent.focus(button)
  expect(screen.getByRole('tooltip')).toBeTruthy()
  fireEvent.keyDown(button, { key: 'Escape' })
  expect(screen.queryByRole('tooltip')).toBeNull()
  fireEvent.focus(button)
  fireEvent.blur(button)
  expect(screen.queryByRole('tooltip')).toBeNull()
  fireEvent.mouseEnter(button)
  fireEvent.click(button)
  expect(onClick).toHaveBeenCalledOnce()
  expect(screen.queryByRole('tooltip')).toBeNull()
})

it('shows only the current hint when switching between keyboard and mouse', () => {
  render(
    <div>
      <IconButton icon="audio" label="Audio" />
      <IconButton icon="mixer" label="Mixer" />
    </div>
  )
  const audio = screen.getByRole('button', { name: 'Audio' })
  act(() => audio.focus())
  fireEvent.scroll(audio.parentElement!)
  expect(screen.getByRole('tooltip').textContent).toBe('Audio')
  fireEvent.mouseEnter(screen.getByRole('button', { name: 'Mixer' }))
  expect(screen.getByRole('tooltip').textContent).toBe('Mixer')
})

it('keeps hints outside scrollable controls and inside the fullscreen element', () => {
  const { container } = render(
    <div>
      <IconButton icon="shrink" label="Exit fullscreen" />
    </div>,
  )
  Object.defineProperty(document, 'fullscreenElement', { value: container, configurable: true })
  fireEvent.focus(screen.getByRole('button'))
  expect(screen.getByRole('tooltip').parentElement).toBe(container)
  fireEvent(document, new Event('fullscreenchange'))
  expect(screen.queryByRole('tooltip')).toBeNull()
})

it('tracks language, assigned shortcuts and the current voice state', () => {
  const keys = usePreferences.getState().keys
  usePreferences.setState({ language: 'ru', keys: { ...keys, deaf: 'KeyL' } })
  render(<DeafenButton />)
  const button = screen.getByRole('button', { name: 'Выключить голоса и микрофон' })
  fireEvent.focus(button)
  expect(screen.getByRole('tooltip').querySelector('kbd')?.textContent).toBe('L')
  expect(button.getAttribute('aria-keyshortcuts')).toBe('L')
  fireEvent.click(button)
  expect(button.getAttribute('aria-pressed')).toBe('true')
  act(() => usePreferences.setState({ language: 'en', keys: { ...keys, deaf: '' } }))
  fireEvent.focus(button)
  expect(screen.getByRole('tooltip').textContent).toBe('Hear voices again · mic off')
  expect(button.hasAttribute('aria-keyshortcuts')).toBe(false)
})
