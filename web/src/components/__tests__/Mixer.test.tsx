import { fireEvent, render, screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'

import { Mixer } from '../Mixer'
import { initListening } from '../../stores/listening'
import { savePreferences, usePreferences } from '../../stores/preferences'
import { playMentionSound, playChatSound, playJoinSound, playLeaveSound } from '../../utils/sounds'

vi.mock('../../utils/sounds', () => ({
  playMentionSound: vi.fn(),
  playChatSound: vi.fn(),
  playJoinSound: vi.fn(),
  playLeaveSound: vi.fn(),
}))

it('auditions quiet cinema alerts independently and restores the last nonzero level', () => {
  savePreferences({}, true)
  initListening({ mode: 'cinema' })
  render(<Mixer />)
  const click = (name: string) => fireEvent.click(screen.getByRole('button', { name }))
  click('Mixer')
  click('Preview Mentions')
  click('Preview Join')
  click('Preview Leave')
  click('Preview Chat when watching')
  for (const play of [playMentionSound, playChatSound, playJoinSound, playLeaveSound])
    expect(play).toHaveBeenCalledWith(true)
  fireEvent.click(screen.getByLabelText('Mentions'))
  fireEvent.click(screen.getByLabelText('Join'))
  expect(usePreferences.getState().cinema).toMatchObject({ join: true, leave: false, chat: false, mention: true })
  fireEvent.change(screen.getByRole('slider', { name: 'Alerts' }), { target: { value: '35' } })
  click('Alerts · Mute')
  expect(usePreferences.getState().cinema.alerts).toBe(0)
  click('Cancel')
  click('Mixer')
  click('Alerts · Restore')
  expect(usePreferences.getState().cinema.alerts).toBe(35)
  expect(usePreferences.getState().stream.alerts).toBe(60)
})
