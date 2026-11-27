// Overleaf CLSI CommandRunner backed by latex-sandbox-runner.
// Mounted into the CLSI container as app/js/DockerRunner.js (the slot of the
// Server Pro component); DOCKER_RUNNER=true activates it via
// CommandRunner.js. Compiles, SyncTeX lookups and word counts go to the
// sandbox adapter; everything else (pandoc, image conversions, ...) runs
// locally exactly like CE's LocalCommandRunner.
import { spawn } from 'node:child_process'
import { promisify } from 'node:util'
import Path from 'node:path'
import logger from '@overleaf/logger'

const ADAPTER_URL =
  process.env.SANDBOX_ADAPTER_URL || 'http://127.0.0.1:4030'
const ADAPTER_TOKEN = process.env.SANDBOX_ADAPTER_TOKEN || ''
// Compiles and SyncTeX go to the sandbox; texcount runs locally like CE
// (texcount is not in the sandbox image; it only reads the project's own
// compile dir, no cross-project access).
const SANDBOXED = new Set(['latexmk', 'synctex'])

// Sandbox handles: token may not be known yet when kill() arrives.
const handles = new Map()
// Local fallback: pids killed on purpose, for the close handler.
const killedPids = new Set()

async function call(pathname, body) {
  const res = await fetch(ADAPTER_URL + pathname, {
    method: 'POST',
    headers: {
      'content-type': 'application/json',
      authorization: `bearer ${ADAPTER_TOKEN}`,
    },
    body: JSON.stringify(body),
  })
  const text = await res.text()
  if (!res.ok) {
    throw new Error(`sandbox adapter ${pathname}: ${res.status} ${text}`)
  }
  return JSON.parse(text)
}

function once(fn) {
  let done = false
  return (...args) => {
    if (!done) {
      done = true
      fn(...args)
    }
  }
}

function finish(callback, error, output) {
  // Same contract as LocalCommandRunner: exit 1 is 'exited' (chktex/latexmk
  // failure), a kill is 'terminated'.
  if (error) return callback(error)
  if (output.exitCode === 1) {
    const err = new Error('exited')
    err.code = 1
    return callback(err)
  }
  callback(null, output)
}

const CommandRunner = {
  run(
    projectId,
    command,
    directory,
    image,
    timeout,
    environment,
    compileGroup,
    cwd,
    callback
  ) {
    callback = once(callback)
    if (!SANDBOXED.has(command[0])) {
      return runLocally(projectId, command, directory, cwd, callback)
    }
    const handle = `sandbox-${process.pid}-${handles.size}-${Date.now()}`
    const state = { token: null, killed: false }
    handles.set(handle, state)
    call('/run', { projectId, command, directory, timeoutMs: timeout, cwd })
      .then(async ({ token }) => {
        state.token = token
        if (state.killed) {
          await call('/stop', { token }).catch(() => {})
          const err = new Error('terminated')
          err.terminated = true
          callback(err)
          return
        }
        const res = await call('/result', { token })
        if (res.terminated) {
          const err = new Error('terminated')
          err.terminated = true
          callback(err)
        } else if (res.timedOut) {
          const err = new Error('timed out')
          err.timedout = true
          callback(err)
        } else {
          finish(callback, null, res)
        }
      })
      .catch(err => callback(err))
    return handle
  },

  kill(handle, callback) {
    if (callback == null) callback = () => {}
    const state = handles.get(handle)
    if (state != null) {
      state.killed = true
      if (state.token != null) {
        call('/stop', { token: state.token }).then(
          () => callback(),
          err => callback(err)
        )
      } else {
        callback() // not started yet; stopped the moment the token arrives
      }
      return
    }
    // Local fallback: kill the whole process group.
    try {
      killedPids.add(handle)
      process.kill(-handle)
    } catch (err) {
      killedPids.delete(handle)
      return callback(err)
    }
    callback()
  },

  canRunSyncTeXInOutputDir() {
    return true
  },
}

// CE parity for commands the sandbox does not handle: a copy of
// LocalCommandRunner's spawn path.
function runLocally(projectId, command, directory, cwd, callback) {
  const spawnCwd = cwd ? Path.join(directory, cwd) : directory
  command = command.map(arg => arg.toString().replace('$COMPILE_DIR', directory))
  logger.debug({ projectId, command, directory, cwd: spawnCwd }, 'running command locally')
  const env = {}
  for (const key in process.env) env[key] = process.env[key]
  const proc = spawn(command[0], command.slice(1), {
    cwd: spawnCwd,
    env,
    stdio: ['pipe', 'pipe', 'ignore'],
    detached: true,
  })
  let stdout = ''
  proc.stdout.setEncoding('utf8').on('data', data => (stdout += data))
  proc.on('error', function (err) {
    killedPids.delete(proc.pid)
    logger.err({ err, projectId, command, directory }, 'error running command')
    callback(err)
  })
  proc.on('close', function (code, signal) {
    const wasKilled = killedPids.delete(proc.pid)
    if (signal === 'SIGTERM' || wasKilled) {
      const err = new Error('terminated')
      err.terminated = true
      callback(err)
    } else {
      finish(callback, null, { stdout, exitCode: code })
    }
  })
  return proc.pid
}

CommandRunner.promises = {
  run: promisify(CommandRunner.run),
  kill: promisify(CommandRunner.kill),
}

export default CommandRunner
