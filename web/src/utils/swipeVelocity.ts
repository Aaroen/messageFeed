const velocityWindowMS = 100
const minimumSampleSpanMS = 8

type VelocitySample = {
  position: number
  timestamp: number
}

export type SwipeVelocityTracker = {
  record: (position: number, timestamp: number) => void
  velocity: () => number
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

  function velocity() {
    if (samples.length < 2) {
      return 0
    }
    const last = samples[samples.length - 1]
    for (let index = samples.length - 2; index >= 0; index -= 1) {
      const span = last.timestamp - samples[index].timestamp
      if (span >= minimumSampleSpanMS) {
        return (last.position - samples[index].position) / span
      }
    }
    return 0
  }

  function reset() {
    samples = []
  }

  return { record, velocity, reset }
}
