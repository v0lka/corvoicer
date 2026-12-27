import { expect, it } from 'vitest'

import { cadence, hintFloor } from '../polling'

it('reserves the shared IP budget for interactive actions up to capacity', () => {
  for (let size = 1; size <= 16; size++) {
    const rate = (['cinema', 'delegation', 'chat'] as const)
      .reduce((sum, channel) => sum + size * 1000 / cadence(channel, size), 0)
    expect(rate).toBeLessThan(7.5)
    expect(rate - size * 1000 / cadence('chat', size) + size * 1000 / hintFloor(size)).toBeLessThanOrEqual(8.5)
  }
  expect(cadence('cinema', 16, 1)).toBe(8000)
  expect(cadence('delegation', 16, 10)).toBe(60000)
})
