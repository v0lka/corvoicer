const assert = require('node:assert/strict')

// Real embedded client, default server limits and one loopback address.
// Do not print page contents, request bodies, session IDs or OBS settings.
module.exports = async ({ browser, origin, a, post, sleep }) => {
  const button = (page, name) => page.getByRole('button', { name, exact: true })
  // The connected StatusBar control is an IconButton whose accessible name is
  // the full diagnostics label, not a bare "Connected".
  const connected = (page) => button(page, 'Connected · Connection details')
  const clients = []
  const counts = new Map()
  let measuring = false
  for (let i = 0; i < 16; i++) {
    const page = await browser.newPage({ locale: 'en-US', reducedMotion: 'reduce' })
    page.setDefaultTimeout(15000)
    if (!i) {
      await page.goto(origin + '/health')
      await page.evaluate((session) => {
        localStorage.setItem('corvoicer_session', JSON.stringify(session))
      }, { roomId: a.room_id, participantId: a.owner_session_id, role: 'owner' })
      await page.goto(origin)
    } else {
      await page.goto(origin + '/?token=' + encodeURIComponent(a.invite_token))
      const name = page.getByPlaceholder('Your display name')
      await name.fill('Guest')
      await name.press('Enter')
    }
    await connected(page).waitFor()
    page.on('response', (response) => {
      if (!measuring || !response.url().includes('/api/v1/')) return
      const status = response.status()
      counts.set(status, (counts.get(status) ?? 0) + 1)
    })
    clients.push(page)
    await sleep(900)
  }
  measuring = true
  await sleep(21000)
  console.log('16 clients, 21 seconds', Object.fromEntries(counts))
  assert.ok(counts.get(200) > 80)
  assert.equal(counts.get(429) ?? 0, 0)
  const cinema = '/' + a.room_id + '/cinema'
  const participant_session_id = a.owner_session_id
  const view = await post(cinema, { action: 'sync', participant_session_id })
  const collected = await post(cinema, { action: 'collect', version: view.version, participant_session_id })
  assert.equal(collected.phase, 'checking')
  const viewer = clients.at(-1)
  const answer = viewer.waitForResponse((response) =>
    response.url().endsWith('/cinema') && response.request().postDataJSON().action === 'status')
  await button(viewer, 'Ready').click()
  const self = (await (await answer).json()).people.find((person) => person.self)
  assert.equal(self.status, 'ready')
  const label = await viewer.locator('[aria-label="Team voice"] li').evaluateAll((nodes) =>
    nodes.find((node) => node.innerText.includes('(You)'))?.innerText.match(/Guest · [0-9]+/)?.[0])
  assert.equal(label, self.name)
  const endpoint = '/' + a.room_id + '/stream/'
  const slot = await post(endpoint + 'start', { participant_session_id })
  const waiting = (page) => page.locator('.room-tools [role=status]').filter({ hasText: 'Waiting for OBS' })
  await waiting(viewer).waitFor()
  const stopped = await post(endpoint + 'stop', { participant_session_id, stream_session_id: slot.stream_session_id })
  assert.equal(stopped.stopped, true)
  await waiting(viewer).waitFor({ state: 'hidden' })
  const leave = viewer.waitForResponse((response) => response.url().endsWith('/leave'))
  await button(viewer, 'Leave').click()
  assert.equal((await leave).status(), 200)
  assert.equal(counts.get(429) ?? 0, 0)
  console.log('ready, preparation, cancellation and exit verified')
  measuring = false

  // Keep injected errors out of the shared-IP load measurement.
  const limited = (route) => route.fulfill({
    status: 429, json: { error: { code: 'RATE_LIMITED', message: 'Retry later' } },
  })
  const host = clients[0]
  let attempts = 0
  host.on('request', (req) => { if (req.url().endsWith('/rejoin')) attempts++ })
  await host.route('**/rejoin', limited, { times: 1 })
  await host.reload()
  await connected(host).waitFor()
  assert.equal(attempts, 2)
  await button(host, 'Close for everyone').waitFor()

  const guest = clients[1]
  let rejoins = 0, leaves = 0
  guest.on('request', (req) => {
    if (req.url().endsWith('/rejoin')) rejoins++
    if (req.url().endsWith('/leave')) leaves++
  })
  await guest.route('**/leave', limited)
  await button(guest, 'Leave').click()
  await button(guest, 'Retry exit').waitFor()
  assert.equal(leaves, 3)
  assert.ok(await guest.evaluate(() => {
    const saved = JSON.parse(localStorage.corvoicer_session)
    return saved.leaving && !saved.whipInfo && !saved.inviteToken && !saved.streamSessionId
  }))
  await guest.unroute('**/leave')
  // Let the server commit, then drop the first acknowledgement.
  let committed = false
  await guest.route('**/leave', async (route) => {
    const response = await route.fetch()
    committed = response.status() === 200
    await route.abort()
  }, { times: 1 })
  await guest.reload()
  await guest.waitForFunction(() => !localStorage.corvoicer_session)
  assert.ok(committed)
  assert.equal(leaves, 5)
  assert.equal(rejoins, 0)
  console.log('owner rejoin, interrupted exit, reload and lost acknowledgement verified')
}
