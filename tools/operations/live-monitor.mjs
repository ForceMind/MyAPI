import { readFile, readdir, statfs } from 'node:fs/promises'
import { freemem, loadavg, totalmem } from 'node:os'

async function read(path, signal) {
  signal.throwIfAborted()
  try {
    return await readFile(path, { encoding: 'utf8', signal })
  } catch {
    signal.throwIfAborted()
    return ''
  }
}

const pair = (read, write) => [read, write].every(Number.isSafeInteger) ? { read, write } : null

async function processRow(pid, signal) {
  const stat = await read(`/proc/${pid}/stat`, signal)
  const end = stat.lastIndexOf(')')
  if (end < 0) return null
  const name = stat.slice(stat.indexOf('(') + 1, end).replace(/[\x00-\x1f\x7f]/g, ' ')
  const fields = stat.slice(end + 2).trim().split(/\s+/).map(Number)
  const cpuTime = fields[11] + fields[12]
  const startedAt = fields[19]
  const rss = Number((await read(`/proc/${pid}/status`, signal)).match(/^VmRSS:\s+(\d+)\s+kB$/m)?.[1]) * 1024
  if (!name || !Number.isSafeInteger(startedAt) || startedAt <= 0 || !Number.isSafeInteger(cpuTime) || cpuTime < 0) return null
  return { pid, name, started_at: startedAt, cpu_time: cpuTime, rss: Number.isSafeInteger(rss) ? rss : null }
}

async function diskCounters(signal) {
  const devices = await readdir('/sys/block').catch(() => [])
  const physical = new Set()
  for (const name of devices) {
    signal.throwIfAborted()
    if (/^(loop|ram)/.test(name)) continue
    const slaves = await readdir(`/sys/block/${name}/slaves`).catch(() => null)
    if (slaves?.length === 0) physical.add(name)
  }
  let readBytes = 0, writtenBytes = 0, found = false
  for (const line of (await read('/proc/diskstats', signal)).split('\n')) {
    const fields = line.trim().split(/\s+/)
    if (!physical.has(fields[2])) continue
    readBytes += Number(fields[5]) * 512
    writtenBytes += Number(fields[9]) * 512
    found = true
  }
  return found ? pair(readBytes, writtenBytes) : null
}

async function networkCounters(signal) {
  let receive = 0, transmit = 0, found = false
  for (const line of (await read('/proc/net/dev', signal)).split('\n').slice(2)) {
    const [name, counters] = line.split(':')
    if (!counters || name.trim() === 'lo') continue
    const fields = counters.trim().split(/\s+/)
    receive += Number(fields[0])
    transmit += Number(fields[8])
    found = true
  }
  return found ? pair(receive, transmit) : null
}

export async function readHostMonitor(signal) {
  const cpu = (await read('/proc/stat', signal)).split('\n')[0].trim().split(/\s+/).slice(1, 9).map(Number)
  if (cpu.length !== 8 || !cpu.every(n => Number.isSafeInteger(n) && n >= 0)) throw new Error('CPU counters unavailable')
  const total = cpu.reduce((sum, n) => sum + n, 0)
  const [root, disk, network, memInfo, pids] = await Promise.all([
    statfs('/').catch(() => null), diskCounters(signal), networkCounters(signal),
    read('/proc/meminfo', signal), readdir('/proc').catch(() => null),
  ])
  const memory = totalmem()
  const available = Number(memInfo.match(/^MemAvailable:\s+(\d+)\s+kB$/m)?.[1]) * 1024
  const processes = pids ? [] : null
  const candidates = pids?.filter(name => /^[1-9][0-9]*$/.test(name)).map(Number) ?? []
  const selected = candidates.sort((a, b) => a - b).slice(0, 512)
  for (let i = 0; i < selected.length; i += 16) {
    signal.throwIfAborted()
    const rows = await Promise.all(selected.slice(i, i + 16).map(pid => processRow(pid, signal)))
    processes.push(...rows.filter(Boolean))
  }
  signal.throwIfAborted()
  return {
    cpu_total: total, cpu_busy: total - cpu[3] - cpu[4],
    memory_used: memory - (Number.isFinite(available) ? available : freemem()), memory_size: memory,
    disk_free: root ? root.bavail * root.bsize : null, load: loadavg()[0], disk, network, processes,
    processes_truncated: candidates.length > selected.length,
  }
}
