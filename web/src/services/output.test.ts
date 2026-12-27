import { afterEach, expect, it, vi } from 'vitest'

import { canSelectOutput, checkOutput, chooseOutput, followOutput, useOutput } from './output'

function track() {
  const el = {
    sinkId: '',
    setSinkId: vi.fn(async (id: string) => {
      el.sinkId = id
    }),
  }
  const release = followOutput(el as unknown as HTMLMediaElement)
  return { el, release }
}
afterEach(() => useOutput.setState({ device: '', warning: null }))
it('follows the selected output on both existing and newly attached audio and falls back on unplug', async () => {
  const old = track()
  await chooseOutput('phones')
  const fresh = track()
  expect([old.el.sinkId, fresh.el.sinkId]).toEqual(['phones', 'phones'])
  old.release()
  checkOutput([])
  expect(fresh.el.sinkId).toBe('')
  expect(old.el.sinkId).toBe('phones')
  expect(useOutput.getState().warning).toBe('lost')
  fresh.release()
})
it('reports unsupported or denied sink selection without blocking the default', async () => {
  expect(canSelectOutput()).toBe(false)
  const { el, release } = track()
  el.setSinkId.mockRejectedValueOnce(new DOMException('Denied', 'NotAllowedError'))
  await chooseOutput('phones')
  expect(useOutput.getState()).toMatchObject({ device: '', warning: 'denied' })
  release()
})
