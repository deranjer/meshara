import type { Plate } from './api'
import type { BuildPlate } from './BuildPlates'

export type MeasurementPoint = {
  point: [number, number, number]
  source: 'surface' | 'edge' | 'vertex'
}

export function mountViewer(element: HTMLElement, plate: Plate): {
  dimensions: number[]
  minimum: number[]
  maximum: number[]
  triangles: number
  reset: () => void
  setBuildPlate: (preset: BuildPlate | undefined, dark: boolean) => void
  measurement: {
    setMode: (active: boolean, snap: boolean, onChange: (points: MeasurementPoint[]) => void) => void
    clear: () => void
  }
  dispose: () => void
}
