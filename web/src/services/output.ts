import { create } from 'zustand'

interface Output {
  device: string
  warning: 'lost' | 'denied' | 'blocked' | null
}

export const useOutput = create<Output>(() => ({ device: '', warning: null }))
const media = new Set<HTMLMediaElement>()
export const canSelectOutput = () => typeof HTMLMediaElement.prototype.setSinkId === 'function'

async function route(el: HTMLMediaElement, device: string) {
  if (!el.setSinkId || el.sinkId === device) return
  await el.setSinkId(device)
  if (media.has(el) && useOutput.getState().device !== device) await route(el, useOutput.getState().device)
}

export async function chooseOutput(device: string) {
  useOutput.setState({ device, warning: null })
  try {
    await Promise.all([...media].map((el) => route(el, device)))
  } catch {
    if (useOutput.getState().device === device) await fallback('denied')
  }
}

async function fallback(warning: 'lost' | 'denied') {
  useOutput.setState({ device: '', warning })
  await Promise.allSettled([...media].map((el) => route(el, '')))
}

export function checkOutput(devices: MediaDeviceInfo[]) {
  const { device } = useOutput.getState()
  if (device && !devices.some((d) => d.kind === 'audiooutput' && d.deviceId === device)) void fallback('lost')
}

export function followOutput(el: HTMLMediaElement) {
  media.add(el)
  const { device } = useOutput.getState()
  void route(el, device).catch(() => {
    if (media.has(el) && device === useOutput.getState().device) void fallback('denied')
  })
  return () => {
    media.delete(el)
  }
}

// A local oscillator routed through a media element exercises the actual sink,
// without requesting input devices or changing event preferences.
export async function testOutput() {
  let ctx: AudioContext | undefined
  let el: HTMLAudioElement | undefined
  let stream: MediaStream | undefined
  useOutput.setState({ warning: null })
  try {
    ctx = new AudioContext()
    const dest = ctx.createMediaStreamDestination()
    const oscillator = ctx.createOscillator()
    const gain = ctx.createGain()
    gain.gain.value = 0.08
    oscillator.connect(gain).connect(dest)
    el = new Audio()
    stream = dest.stream
    el.srcObject = stream
    media.add(el)
    await route(el, useOutput.getState().device)
    await ctx.resume()
    await el.play()
    oscillator.start()
    await new Promise<void>((resolve) => {
      oscillator.onended = () => resolve()
      oscillator.stop(ctx!.currentTime + 0.4)
    })
  } catch {
    useOutput.setState({ warning: 'blocked' })
  } finally {
    if (el) {
      media.delete(el)
      el.pause()
      el.srcObject = null
    }
    stream?.getTracks().forEach((track) => track.stop())
    await ctx?.close()
  }
}
