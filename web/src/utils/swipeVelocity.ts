const velocityWindowMS = 100
const minimumSampleSpanMS = 8

type VelocitySample = {
  position: number
  timestamp: number
}

export type SwipeVelocityTracker = {
  record: (position: number, timestamp: number) => void
  velocity: (now?: number) => number
  reset: () => void
}

export function createSwipeVelocityTracker(): SwipeVelocityTracker {
  let samples: VelocitySample[] = []

  function record(position: number, timestamp: number) {
    if (!Number.isFinite(position) || !Number.isFinite(timestamp)) {
      return
    }
    samples.push({ position, timestamp })
    const cutoff = timestamp - velocityWindowMS
    while (samples.length > 1 && samples[0].timestamp < cutoff) {
      samples.shift()
    }
  }

  function velocity(now?: number) {
    if (samples.length === 0) {
      return 0
    }
    const end = now ?? samples[samples.length - 1].timestamp
    const cutoff = end - velocityWindowMS
    while (samples.length > 0 && samples[0].timestamp < cutoff) {
      samples.shift()
    }
    if (samples.length < 2) {
      return 0
    }
    const first = samples[0]
    const last = samples[samples.length - 1]
    const span = last.timestamp - first.timestamp
    if (span < minimumSampleSpanMS) {
      return 0
    }
    return (last.position - first.position) / span
  }

  function reset() {
    samples = []
  }

  return { record, velocity, reset }
}
