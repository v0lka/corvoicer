const { spawn, execFileSync } = require('node:child_process'),
  { randomBytes } = require('node:crypto'),
  fs = require('node:fs'),
  path = require('node:path')
const { chromium } = require('playwright')
const { setTimeout: sleep } = require('node:timers/promises')
// Launch an isolated local stack. No deployment configuration or existing profile is read.
const os = require('node:os')
const net = require('node:net')
const base = path.resolve(__dirname, '../../..')
const task = process.argv[2]
const stability = task === 'stability'
if (!['media', 'chat', 'stability'].includes(task)) throw Error('Use node run.cjs media, chat or stability')
const work = fs.mkdtempSync(path.join(os.tmpdir(), 'corvoicer-stage0-'))
const key = () => randomBytes(32).toString('hex')
const admin = key(),
  api = key().slice(0, 16),
  secret = key(),
  host = '127.0.0.1',
  lk = 'ws://' + host + ':17880',
  origin = 'http://' + host + ':18084',
  whip = 'http://' + host + ':17985/w'
const redis = '127.0.0.1:16389'
const kids = []
let closing = false
function run(cmd, args, env = {}) {
  const child = spawn(cmd, args, {
    cwd: work,
    env: { PATH: process.env.PATH, HOME: work, TMPDIR: work, ...env },
    stdio: 'ignore',
  })
  kids.push(child)
  // Do not forward service logs, credentials or message bodies.
  child.on('error', () => console.error('Cannot start', path.basename(cmd)))
  child.on('exit', (code) => {
    if (!closing) console.error(path.basename(cmd), 'exited', code)
  })
  return child
}
function free(port) {
  return new Promise((ok, fail) => {
    const listener = net.createServer()
    listener.on('error', fail)
    listener.listen(port, host, () => listener.close(ok))
  })
}
async function waitFor(child, port) {
  for (let attempt = 0; attempt < 80; attempt++) {
    if (closing || child.exitCode !== null || !child.pid) break
    const ready = await new Promise((ok) => {
      const s = net.createConnection({ host, port })
      s.once('error', () => ok(false))
      s.once('connect', () => {
        s.destroy()
        ok(true)
      })
    })
    if (ready) return
    await sleep(125)
  }
  throw Error('Service unavailable on port ' + port)
}
const rtc = {
  node_ip: host,
  use_external_ip: false,
  enable_loopback_candidate: true,
  interfaces: { includes: [process.platform === 'darwin' ? 'lo0' : 'lo'] },
  stun_servers: [],
}
const shared = { redis: { address: redis }, logging: { level: 'error' } }
// JSON is valid YAML. Keep the two configs in the child environments only.
const server = JSON.stringify({
  ...shared,
  port: 17880,
  bind_addresses: [host],
  rtc: { ...rtc, port_range_start: 52200, port_range_end: 52248, tcp_port: 17881 },
  keys: { [api]: secret },
  ingress: { whip_base_url: whip },
})
const ingress = JSON.stringify({
  ...shared,
  ws_url: lk,
  api_key: api,
  api_secret: secret,
  rtc_config: { ...rtc, port_range_start: 52300, port_range_end: 52348 },
  whip_port: 17985,
  whip_bind_addr: host,
  rtmp_port: 0,
  enable_transcoding: false,
})
async function main() {
  const ports = [16389, 17880, 17881, 18084]
  if (task === 'media' || stability) ports.push(17985)
  await Promise.all(ports.map(free))
  const binary = path.join(work, 'control')
  execFileSync('go', ['build', '-o', binary, './cmd/server'], {
    cwd: path.join(base, 'server'),
    stdio: 'ignore',
  })
  const db = run('redis-server', ['--bind', host, '--port', '16389', '--save', '', '--appendonly', 'no'])
  await waitFor(db, 16389)
  const lkServer = run('livekit-server', [], { LIVEKIT_CONFIG: server })
  await waitFor(lkServer, 17880)
  const control = run(binary, [], {
    ADMIN_TOKEN: admin,
    INVITE_TOKEN_SECRET: key(),
    LIVEKIT_HOST: lk,
    LIVEKIT_API_KEY: api,
    LIVEKIT_API_SECRET: secret,
    WHIP_BASE_URL: whip,
    SERVER_PORT: '18084',
    BIND_ADDR: host,
    DATABASE_PATH: path.join(work, 'control.db'),
  })
  await waitFor(control, 18084)
  if (task === 'media' || stability) {
    const ing = run('ingress', [], { INGRESS_CONFIG_BODY: ingress })
    await waitFor(ing, 17985)
    await sleep(1500)
  }
  const post = async (p, x) => {
    const r = await fetch(origin + '/api/v1/rooms' + p, {
      method: 'POST',
      redirect: 'error',
      signal: AbortSignal.timeout(15000),
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify(x),
    })
    const v = await r.json()
    if (!r.ok) throw Error('API ' + r.status + ' ' + v.error?.code)
    return v
  }
  const a = await post('', { owner_display_name: 'A', admin_token: admin, mode: stability ? 'cinema' : 'stream' })
  const b = !stability && await post('/join', { display_name: 'B', invite_token: a.invite_token })
  const browser = await chromium.launch({
    channel: 'chrome',
    headless: true,
    args: ['--autoplay-policy=no-user-gesture-required', ...(stability ? [
      '--disable-background-timer-throttling', '--disable-backgrounding-occluded-windows',
      '--disable-renderer-backgrounding',
    ] : [])],
  })
  try {
    if (stability) {
      await require('./stability.cjs')({ browser, origin, a, post, sleep })
      return
    }
    const bundle =
      task === 'chat' &&
      (await require(base + '/web/node_modules/esbuild').build({
        bundle: true,
        write: false,
        define: { 'import.meta.env.DEV': 'false' },
        stdin: {
          contents: fs.readFileSync(path.join(__dirname, 'hooks.mjs'), 'utf8'),
          resolveDir: base + '/web',
        },
      }))
    const clients = []
    for (const user of [a, b]) {
      const p = await browser.newPage()
      await p.goto(origin + '/health')
      await p.addScriptTag({
        path: base + '/web/node_modules/livekit-client/dist/livekit-client.umd.js',
      })
      if (bundle) await p.addScriptTag({ content: bundle.outputFiles[0].text })
      await p.evaluate(async (user) => {
        window.u = user
        window.r = new LivekitClient.Room({ adaptiveStream: true, dynacast: true })
        window.R = LivekitClient.RoomEvent
        await r.connect(u.livekit_url, u.livekit_token)
      }, user)
      clients.push(p)
    }
    console.log(
      'connected',
      browser.version(),
      await clients[1].evaluate(() => r.remoteParticipants.size),
    )
    await require('./' + task + '.cjs')({ clients, a, post, sleep, whip })
  } finally {
    await browser.close()
    await post('/' + a.room_id + '/close', { participant_session_id: a.owner_session_id }).catch(
      () => {},
    )
  }
}
function end() {
  closing = true
  for (const c of kids.slice().reverse()) if (c.exitCode === null) c.kill('SIGTERM')
}
process.once('SIGINT', end)
process.once('SIGTERM', end)
main()
  .catch((e) => {
    // Only location and known failure classes are safe to print.
    console.error(
      'stage0',
      task,
      'failed',
      e.name,
      e.code === 'EADDRINUSE' ? 'port in use' : '',
      e.stack
        .split('\n')
        .filter((l) => l.includes(__dirname))
        .map((l) => path.basename(l))
        .slice(0, 2),
    )
    process.exitCode = 1
  })
  .finally(async () => {
    end()
    await sleep(1000)
    for (const c of kids) if (c.exitCode === null && !c.signalCode) c.kill('SIGKILL')
    fs.rmSync(work, { force: true, recursive: true })
  })
