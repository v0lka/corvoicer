export interface Measurement {
  time: number
  rttMs?: number
  lossPercent?: number
  width?: number
  height?: number
  fps?: number
  kbps?: number
  dropped?: number
}
export interface Counter {
  bytes: number
  time: number
}
const value = (n: unknown) => (typeof n === 'number' && Number.isFinite(n) && n >= 0 ? n : undefined)
const round = (n: number) => Math.round(n * 100) / 100

// Project raw RTCStats onto numbers at the boundary. Never retain candidates,
// their addresses, track labels or arbitrary vendor fields in report state.
export function measure(report: RTCStatsReport | undefined, previous?: Counter) {
  const sample: Measurement = { time: Date.now() }
  let counter: Counter | undefined
  report?.forEach((row) => {
    if (
      row.type === 'candidate-pair' &&
      row.state === 'succeeded' &&
      (row.nominated || row.selected) &&
      value(row.currentRoundTripTime) !== undefined
    )
      sample.rttMs = round(row.currentRoundTripTime * 1000)
    if (row.type !== 'inbound-rtp') return
    if (value(row.packetsLost) !== undefined && value(row.packetsReceived) !== undefined) {
      const total = row.packetsLost + row.packetsReceived
      if (total > 0) sample.lossPercent = round((row.packetsLost * 100) / total)
    }
    if (row.kind !== 'video' && row.mediaType !== 'video') return
    sample.width = value(row.frameWidth)
    sample.height = value(row.frameHeight)
    sample.fps = value(row.framesPerSecond)
    sample.dropped = value(row.framesDropped)
    if (value(row.bytesReceived) !== undefined && value(row.timestamp) !== undefined) {
      counter = { bytes: row.bytesReceived, time: row.timestamp }
      if (previous && counter.time > previous.time && counter.bytes >= previous.bytes)
        sample.kbps = round((8 * (counter.bytes - previous.bytes)) / (counter.time - previous.time))
    }
  })
  return { sample, counter }
}

export const metrics = ['rttMs', 'lossPercent', 'width', 'height', 'fps', 'kbps', 'dropped'] as const
const categories = ['offline', 'source_lost', 'audio_blocked', 'no_media', 'stats_unavailable', 'none']
export function diagnosticReport(sample: Measurement, category: string) {
  const report: Record<string, string | number | null> = {
    time: new Date(value(sample.time) ?? Date.now()).toISOString(),
    category: categories.includes(category) ? category : 'unknown',
  }
  for (const key of metrics) report[key] = value(sample[key]) ?? null
  return JSON.stringify(report, null, 2)
}
