import ELK from 'elkjs/lib/elk-api'
import type { LayoutEngine } from './layout'

interface Running {
  elk: InstanceType<typeof ELK>
  engine: LayoutEngine
}

let running: Running | undefined

// The ELK wrapper settles a layout only on a message from the worker, so a worker that cannot load its script (an
// asynchronous `error`) would leave the layout pending for good. Each layout under way holds a reject callback that
// a worker failure calls; it is removed when the layout settles, so a healthy worker keeps nothing.
function start(): Running {
  const pending = new Set<(e: Error) => void>()
  let failure: Error | undefined
  const fail = (e: Error): void => {
    failure = e
    for (const reject of [...pending]) reject(e)
    pending.clear()
  }
  const elk = new ELK({
    workerFactory: () => {
      const w = new Worker(new URL('elkjs/lib/elk-worker.min.js', import.meta.url))
      w.addEventListener('error', (e) => fail(new Error(`The layout worker failed: ${e.message || 'it could not be loaded'}`)))
      w.addEventListener('messageerror', () => fail(new Error('The layout worker sent an answer that could not be read')))
      return w
    },
  })
  const engine: LayoutEngine = {
    layout: (graph) =>
      new Promise((resolve, reject) => {
        if (failure) return reject(failure)
        pending.add(reject)
        elk.layout(graph).then(resolve, reject).finally(() => pending.delete(reject))
      }),
  }
  return { elk, engine }
}

/** The ELK engine, running in a web worker so layout never blocks the page. */
export function workerEngine(): LayoutEngine {
  running ??= start()
  return running.engine
}

/** Ends the worker and forgets the engine, so the next `workerEngine()` starts a new one. */
export function dropEngine(): void {
  running?.elk.terminateWorker()
  running = undefined
}
