module.exports = async ({ clients: [A, B], a, post, sleep, whip }) => {
  const start = await post('/' + a.room_id + '/stream/start', {
    participant_session_id: a.owner_session_id,
  })
  console.log('WHIP configured', start.whip_url === whip)
  await B.evaluate(async () => {
    await r.disconnect()
    // Measure every peer, including receivers no longer attached to the DOM.
    window.peerList = []
    const BrowserPC = window.RTCPeerConnection
    window.RTCPeerConnection = class extends BrowserPC {
      constructor(...args) {
        super(...args)
        peerList.push(this)
      }
    }
    window.streamOn = false
    window.events = []
    window.nodes = new Map()
    const isStream = (p) => p.identity.startsWith('stream:')
    window.toggle = (enabled) => {
      streamOn = enabled
      for (const p of r.remoteParticipants.values())
        for (const pub of p.trackPublications.values()) pub.setSubscribed(!isStream(p) || enabled)
    }
    r.on(R.TrackPublished, (pub, p) => pub.setSubscribed(!isStream(p) || streamOn))
    r.on(R.TrackSubscribed, (track, pub, p) => {
      const el = track.attach()
      el.autoplay = true
      el.playsInline = true
      const kind = isStream(p) ? track.kind : 'voice'
      el.dataset.kind = kind
      document.body.append(el)
      nodes.set(track, { kind, el })
      events.push('+' + kind)
    })
    r.on(R.TrackUnsubscribed, (t) => {
      const item = nodes.get(t)
      if (item) {
        t.detach(item.el)
        item.el.remove()
        events.push('-' + item.kind)
        nodes.delete(t)
      }
    })
    r.on(R.Reconnecting, () => events.push('reconnecting'))
    r.on(R.Reconnected, () => {
      events.push('reconnected')
      toggle(streamOn)
    })
    await r.connect(u.livekit_url, u.livekit_token, { autoSubscribe: false })
    toggle(false)
    window.stats = async () => {
      const data = { voice: 0, audio: 0, video: 0, frames: 0, allRtp: 0 }
      for (const conn of peerList)
        if (conn.connectionState === 'connected') {
          const raw = await conn.getStats()
          raw.forEach((x) => {
            if (x.type === 'inbound-rtp') data.allRtp += x.bytesReceived
          })
        }
      for (const [t, { kind }] of nodes) {
        const stats = await t.getRTCStatsReport()
        stats?.forEach((x) => {
          if (x.type === 'inbound-rtp') {
            data[kind] += x.bytesReceived
            data.frames += x.framesDecoded || 0
          }
        })
      }
      return data
    }
  })
  const offer = await A.evaluate(async () => {
    window.ctx = new AudioContext()
    await ctx.resume()
    function tone(freq) {
      const o = ctx.createOscillator(),
        dest = ctx.createMediaStreamDestination()
      o.frequency.value = freq
      o.connect(dest)
      o.start()
      return dest.stream.getAudioTracks()[0]
    }
    await r.localParticipant.publishTrack(tone(430), { source: LivekitClient.Track.Source.Microphone })
    window.pc = new RTCPeerConnection({ iceServers: [] })
    const stream = new MediaStream()
    stream.addTrack(tone(850))
    const canvas = document.createElement('canvas')
    canvas.width = 320
    canvas.height = 180
    const g = canvas.getContext('2d')
    setInterval(() => {
      g.fillStyle = 'navy'
      g.fillRect(0, 0, 320, 180)
      g.fillStyle = 'white'
      g.fillRect((Date.now() / 10) % 320, 40, 25, 25)
    }, 60)
    stream.addTrack(canvas.captureStream(15).getVideoTracks()[0])
    for (const t of stream.getTracks())
      pc.addTransceiver(t, { direction: 'sendonly', streams: [stream] })
    await pc.setLocalDescription(await pc.createOffer())
    if (pc.iceGatheringState !== 'complete')
      await new Promise((ok) => {
        pc.onicegatheringstatechange = () => {
          if (pc.iceGatheringState === 'complete') ok()
        }
        setTimeout(ok, 2500)
      })
    return pc.localDescription.sdp
  })
  const res = await fetch(whip, {
    method: 'POST',
    redirect: 'error',
    headers: { 'Content-Type': 'application/sdp', Authorization: 'Bearer ' + start.whip_bearer_token },
    body: offer,
    signal: AbortSignal.timeout(15000),
  })
  console.log('WHIP POST', res.status)
  if (!res.ok) throw Error('WHIP failed')
  await A.evaluate(async (sdp) => pc.setRemoteDescription({ type: 'answer', sdp }), await res.text())
  async function measure(label, watching) {
    await sleep(2500)
    console.log('WHIP peer', await A.evaluate(() => pc.connectionState))
    const sample = await B.evaluate(async () => {
      const begin = await stats()
      await new Promise((ok) => setTimeout(ok, 1800))
      const end = await stats()
      return {
        pubs: [...r.remoteParticipants.values()].map((p) => p.trackPublications.size),
        nodes: [...document.querySelectorAll('audio,video')].map((e) => [e.dataset.kind, e.paused]),
        delta: Object.fromEntries(Object.keys(end).map((k) => [k, end[k] - begin[k]])),
        events: events.splice(0),
      }
    })
    console.log(label, sample)
    const { voice, audio, video, frames, allRtp } = sample.delta
    const expected = watching ? 'audio,video,voice' : 'voice'
    if (
      sample.nodes
        .map(([kind]) => kind)
        .sort()
        .join() !== expected ||
      sample.nodes.some(([, paused]) => paused)
    )
      throw Error('Unexpected playback')
    if (
      voice <= 0 ||
      (watching
        ? audio <= 0 || video <= 0 || frames <= 0
        : audio || video || frames || Math.abs(voice - allRtp) > 500)
    )
      throw Error('Unexpected traffic')
  }
  await measure('player', false)
  for (const state of [true, false, true]) {
    await B.evaluate((state) => toggle(state), state)
    await measure(state ? 'watch' : 'play', state)
  }
  await B.evaluate(() => r.simulateScenario('full-reconnect'))
  await B.waitForFunction(() => events.includes('reconnected'), null, { timeout: 16000 })
  await measure('restored', true)
  await B.evaluate(() => toggle(false))
  await measure('off before reconnect', false)
  await B.evaluate(() => r.simulateScenario('full-reconnect'))
  await B.waitForFunction(() => events.includes('reconnected'), null, { timeout: 16000 })
  await measure('restored off', false)
  await A.evaluate(() => pc.close())
}
