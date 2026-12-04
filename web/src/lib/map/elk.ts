import ELK from 'elkjs/lib/elk-api'
import type { LayoutEngine } from './layout'

interface Running {
  elk: InstanceType<typeof ELK>
  engine: LayoutEngine
}

let running: Running | undefined

// The ELK wrapper settles a layout only on a message from the worker, so a worker that cannot load its script (an
// asynchronous `error`) would leave the layout pending for good. The failure is raced against every layout instead.
function start(): Running {
  let fail!: (e: Error) => void
  const failure = new Promise<never>((_, reject) => (fail = reject))
  failure.catch(() => undefined)
  const elk = new ELK({
    workerFactory: () => {
      const w = new Worker(new URL('elkjs/lib/elk-worker.min.js', import.meta.url))
      w.addEventListener('error', (e) => fail(new Error(`The layout worker failed: ${e.message || 'it could not be loaded'}`)))
      w.addEventListener('messageerror', () => fail(new Error('The layout worker sent an answer that could not be read')))
      return w
    },
  })
  return { elk, engine: { layout: (graph) => Promise.race([elk.layout(graph), failure]) } }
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
