const assert = require('node:assert/strict')
module.exports = async ({ clients: [A, B], sleep }) => {
  for (const p of [A, B]) {
    await p.evaluate(() => {
      start()
      window.arrivals = []
      // The shipped useChat hook now owns corvoicer.chat.v2.
      window.topic = 'corvoicer.chat.v2.probe'
      window.read = () => api.getChatHistory(u.room_id, {}, u.owner_session_id ?? u.participant_session_id).then((x) => x.messages)
      window.write = (id, t) => api.sendChatMessage(u.room_id, u.owner_session_id, id, t)
      r.registerTextStreamHandler(topic, async (reader, who) => {
        const text = await reader.readAll()
        const { client_message_id: id, tts } = reader.info.attributes
        const live = {
          client_message_id: id,
          message_id: id,
          text,
          author_id: who.identity,
        }
        arrivals.push({ id, tts, wire: reader.info.id, author: r.remoteParticipants.has(who.identity) })
        store.getState().addMessage(live)
      })
    })
    await p.waitForFunction(() => window.chat)
  }
  // Baseline via actual hooks and SDK, followed by two merge orders on the receiving store.
  await sleep(600)
  await A.evaluate(() => sendChat('stage0-A'))
  await B.waitForFunction(() => store.getState().messages.length === 1, null, { timeout: 5000 })
  const current = await A.evaluate(() => store.getState().messages[0].client_message_id)
  console.log(
    'current hooks',
    await B.evaluate(async (id) => {
      const s = store.getState(),
        lk = s.messages[0],
        h = await read()
      s.prependMessages(h)
      const result = {
        historyServerDifferent: h[0].message_id !== id,
        clientEqualsHistory: id === h[0].client_message_id,
        liveEqualsClient: lk.client_message_id === id,
        serverEqualsLive: h[0].message_id === lk.message_id,
        merged: store.getState().messages.length,
      }
      s.loadMessages(h)
      s.addMessage(lk)
      result.historyFirst = store.getState().messages.length
      s.loadMessages(h)
      return { ...result, reloaded: store.getState().messages.length }
    }, current),
  )
  await sleep(1200)
  console.log(
    'duplicate REST',
    await A.evaluate(
      (id) =>
        write(id, 'stage0-A').then(
          () => 201,
          (e) => [e.status, e.code],
        ),
      current,
    ),
  )
  // Candidate transport. Keep the application ID independent of SDK packet IDs.
  for (const order of ['live-first', 'rest-first', 'rest-error', 'plain']) {
    await sleep(1500)
    const id = await A.evaluate(() => crypto.randomUUID())
    const text = 'stage0-' + order
    const flag = order === 'plain' ? '0' : '1'
    const save = () =>
      A.evaluate(
        ({ id, text }) =>
          write(id, text).then(
            () => 201,
            (e) => e.status || 'network-error',
          ),
        { id, text },
      )
    const send = async () => {
      const wire = await A.evaluate(
        async ({ id, text, flag }) =>
          (
            await r.localParticipant.sendText(text, {
              topic,
              attributes: { client_message_id: id, tts: flag },
            })
          ).id,
        { id, text, flag },
      )
      await B.waitForFunction((id) => arrivals.some((x) => x.id === id), id, { timeout: 6000 })
      return wire
    }
    const load = () => B.evaluate(async () => store.getState().loadMessages(await read()))
    if (order === 'rest-first') {
      assert.equal(await save(), 201)
      await load()
    }
    const wire = await send()
    if (order === 'rest-error') {
      await A.route('**/messages', (route) => route.abort(), { times: 1 })
      console.log(
        'REST outage',
        await save(),
        await B.evaluate(
          async (id) => [
            store.getState().messages.some((m) => m.client_message_id === id),
            (await read()).some((m) => m.client_message_id === id),
          ],
          id,
        ),
      )
    }
    if (order !== 'rest-first') assert.equal(await save(), 201)
    const sample = await B.evaluate(
      async ({ id, text, wire }) => {
        const s = store.getState(),
          h = await read(),
          x = arrivals.find((m) => m.id === id)
        s.prependMessages(h)
        const count = () =>
          store.getState().messages.filter((m) => m.client_message_id === id && m.text === text).length
        const merged = count()
        s.loadMessages(h)
        s.loadMessages(await read())
        const row = h.find((m) => m.client_message_id === id)
        return {
          sameId: row?.client_message_id === x.id,
          wireId: wire === x.wire,
          tts: x.tts,
          knownAuthor: x.author,
          events: arrivals.filter((m) => m.id === id).length,
          merged,
          reload: count(),
          historyTTS: 'tts' in row,
        }
      },
      { id, text, wire },
    )
    console.log(order, sample)
    assert.deepEqual(sample, {
      sameId: true,
      wireId: true,
      tts: flag,
      knownAuthor: true,
      events: 1,
      merged: 1,
      reload: 1,
      historyTTS: false,
    })
  }
  await sleep(1200)
  // The REST session stays active when only the LiveKit transport disconnects.
  await A.evaluate(async () => {
    await r.disconnect()
    await sendChat('stage0-offline')
  })
  await sleep(450)
  console.log(
    'live outage',
    await B.evaluate(async () => ({
      live: store.getState().messages.filter((m) => m.text === 'stage0-offline').length,
      history: (await read()).filter((m) => m.text === 'stage0-offline').length,
    })),
    await A.evaluate(() => ({ senderPending: store.getState().messages.at(-1)?.not_persisted })),
  )
}
