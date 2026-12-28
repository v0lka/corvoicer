import { fireEvent, render, screen } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'

import { Composer } from '../Composer'
import { ChatRow } from '../ChatRow'
import { useListening } from '../../stores/listening'
import { speakable, spokenText, visibleText } from '../../utils/chatText'

beforeEach(() => useListening.setState({ ownerMuted: false }))

it('preserves composition and multiline input, and requests speech only with Ctrl or Command + Enter', () => {
  const onSend = vi.fn()
  const { rerender } = render(<Composer disabled={false} onSend={onSend} />)
  const box = screen.getByRole('textbox')
  const input = () => fireEvent.change(box, { target: { value: 'hello\nworld' } })
  input()
  fireEvent.compositionStart(box)
  fireEvent.keyDown(box, { key: 'Enter' })
  fireEvent.compositionEnd(box)
  fireEvent.keyDown(box, { key: 'Enter', shiftKey: true })
  fireEvent.keyDown(box, { key: 'Enter', keyCode: 229 })
  expect(onSend).not.toHaveBeenCalled()
  rerender(<Composer disabled onSend={onSend} />)
  expect((box as HTMLTextAreaElement).value).toBe('hello\nworld')
  rerender(<Composer disabled={false} onSend={onSend} />)
  fireEvent.keyDown(box, { key: 'Enter' })
  input()
  fireEvent.keyDown(box, { key: 'Enter', ctrlKey: true })
  input()
  fireEvent.keyDown(box, { key: 'Enter' })
  input()
  fireEvent.keyDown(box, { key: 'Enter', metaKey: true })
  expect(onSend.mock.calls.map((args) => args[1])).toEqual([false, true, false, true])
})
it('requests speech with a single click and keeps the next plain send silent', () => {
  const onSend = vi.fn()
  render(<Composer disabled={false} onSend={onSend} />)
  expect(screen.queryByRole('checkbox')).toBeNull()
  const field = screen.getByRole('textbox')
  fireEvent.change(field, { target: { value: 'Привет' } })
  fireEvent.click(screen.getByRole('button', { name: 'Send with speech' }))
  fireEvent.change(field, { target: { value: 'Текст' } })
  fireEvent.click(screen.getByRole('button', { name: 'Send' }))
  expect(onSend.mock.calls).toEqual([['Привет', true], ['Текст', false]])
})
it('keeps plain text available when the owner mutes speech', () => {
  useListening.setState({ ownerMuted: true })
  const onSend = vi.fn()
  render(<Composer disabled={false} onSend={onSend} />)
  const field = screen.getByRole('textbox')
  fireEvent.change(field, { target: { value: 'hello' } })
  expect((screen.getByRole('button', { name: 'Send with speech' }) as HTMLButtonElement).disabled).toBe(true)
  fireEvent.keyDown(field, { key: 'Enter', ctrlKey: true })
  expect(onSend).not.toHaveBeenCalled()
  fireEvent.keyDown(field, { key: 'Enter' })
  expect(onSend).toHaveBeenCalledWith('hello', false)
})
it('counts code points without truncating, and offers text-only delivery when needed', () => {
  const onSend = vi.fn()
  render(<Composer disabled={false} onSend={onSend} />)
  const field = screen.getByRole('textbox')
  const body = 'a' + '🙂'.repeat(1999)
  fireEvent.change(field, { target: { value: body + 'x' } })
  fireEvent.keyDown(field, { key: 'Enter' })
  fireEvent.change(field, { target: { value: body } })
  fireEvent.keyDown(field, { key: 'Enter', ctrlKey: true })
  expect(onSend).not.toHaveBeenCalled()
  fireEvent.keyDown(field, { key: 'Enter' })
  expect(onSend).toHaveBeenCalledWith(body, false)
  expect(speakable('a'.repeat(160))).toBe(true)
  expect(speakable('a'.repeat(161))).toBe(false)
})
it('uses session-only quick phrases and clears edits and draft on exit', () => {
  const onSend = vi.fn()
  const mount = () => render(<Composer disabled={false} onSend={onSend} />)
  const panel = mount()
  fireEvent.change(screen.getByRole('textbox'), { target: { value: 'draft' } })
  const open = () => fireEvent.click(screen.getByRole('button', { name: 'Phrases' }))
  open()
  fireEvent.change(screen.getByLabelText('Phrase 1'), { target: { value: 'new' } })
  fireEvent.click(screen.getAllByText('With speech')[1])
  expect(onSend).toHaveBeenCalledWith('new', true)
  panel.unmount()
  mount()
  expect((screen.getByRole('textbox') as HTMLTextAreaElement).value).toBe('')
  open()
  expect((screen.getByLabelText('Phrase 1') as HTMLInputElement).value).toBe('Yes')
})
it('shares spoiler rules across presentation, announcements and speech', () => {
  const text = 'Go **now** ||secret https://hidden.example|| https://ok.example'
  const msg = { message_id: '1', client_message_id: '1', author_id: 'a', text, created_at: '' }
  render(<ChatRow msg={msg} invite={false} disabled={false} />)
  expect(screen.getAllByRole('link')).toHaveLength(1)
  expect(screen.queryByText(/secret/)).toBeNull()
  expect(visibleText(text)).not.toContain('secret')
  expect(spokenText(text)).toBe('Go now')
  expect(spokenText('gooooo www.example.com ||hidden')).toBe('go')
  expect(speakable('https://example.com ||secret||')).toBe(false)
  fireEvent.click(screen.getByText('Show spoiler'))
  expect(screen.getByText(/secret/)).toBeTruthy()
})

it('only links explicit HTTP(S), without referrer, preview or implicit spoiler disclosure', () => {
  const msg = {
    message_id: '1',
    client_message_id: '1',
    author_id: 'a',
    created_at: '',
    text: 'javascript:https://bad.example //no.test data:x https://safe.test ||first||',
  }
  const panel = render(<ChatRow msg={msg} invite={false} disabled={false} />)
  const link = screen.getByRole('link')
  expect(link.getAttribute('href')).toBe('https://safe.test')
  expect(link.getAttribute('rel')).toBe('noopener noreferrer')
  expect(link.getAttribute('target')).toBe('_blank')
  expect(panel.container.querySelector('[src]')).toBeNull()
  fireEvent.click(screen.getByText('Show spoiler'))
  panel.rerender(<ChatRow msg={{ ...msg, text: '||other||' }} invite={false} disabled={false} />)
  expect(screen.queryByText(/other/)).toBeNull()
})
