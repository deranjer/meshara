import type { Preview } from './api'

export function loadModelPreview(url: string, kind: 'obj' | 'glb', signal: AbortSignal): Promise<Preview>
