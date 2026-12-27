import { expect, it } from 'vitest'

import { diagnosticReport, measure } from './diagnostics'

function stats(...rows: object[]) {
  return new Map(rows.map((row, i) => [String(i), row])) as RTCStatsReport
}

it('projects only numeric diagnostics, sample time and an allowed category', () => {
  const privateFields = {
    id: 'participant-private',
    room: 'room-private',
    address: '192.0.2.1',
    name: 'person-private',
    text: 'message-private',
    token: 'token-private',
    credential: 'secret-private',
  }
  const video = {
    type: 'inbound-rtp',
    kind: 'video',
    frameWidth: 1280,
    frameHeight: 720,
    framesPerSecond: 30,
    framesDropped: 0,
    packetsReceived: 99,
    packetsLost: 1,
    ...privateFields,
  }
  const { counter } = measure(stats({ ...video, bytesReceived: 10, timestamp: 100 }))
  const { sample } = measure(
    stats(
      { ...video, bytesReceived: 300010, timestamp: 1100 },
      { type: 'candidate-pair', state: 'succeeded', nominated: true, currentRoundTripTime: 0.125, ...privateFields }
    ),
    counter
  )
  const untrusted = { ...sample, ...privateFields }
  const report = diagnosticReport(untrusted, 'none')
  expect(JSON.parse(report)).toEqual({
    time: new Date(sample.time).toISOString(),
    category: 'none',
    width: 1280,
    height: 720,
    fps: 30,
    dropped: 0,
    kbps: 2400,
    rttMs: 125,
    lossPercent: 1,
  })
  for (const value of Object.values(privateFields)) {
    expect(report).not.toContain(value)
    expect(JSON.stringify(sample)).not.toContain(value)
  }
})

it('rejects strings, unknown error details, bad counters and unavailable values', () => {
  const { sample } = measure(
    stats({
      type: 'inbound-rtp',
      kind: 'video',
      frameWidth: 'private',
      frameHeight: -1,
      framesPerSecond: Infinity,
      framesDropped: NaN,
      bytesReceived: 3,
      timestamp: 30,
    }),
    { bytes: 100, time: 20 }
  )
  expect(JSON.parse(diagnosticReport(sample, 'private error'))).toEqual({
    time: new Date(sample.time).toISOString(),
    category: 'unknown',
    width: null,
    height: null,
    fps: null,
    dropped: null,
    kbps: null,
    rttMs: null,
    lossPercent: null,
  })
  expect(measure(undefined).sample).toEqual({ time: expect.any(Number) })
})
