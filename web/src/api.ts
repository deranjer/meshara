export type Library = { id: number; name: string; readOnly: boolean; folder?: string }
export type Job = { status: string; checked: number; detail: string; started?: string; visibleProjects?: number; deletedProjects?: number }
export type ProjectFields = {
  title: string
  creator: string
  sourceUrl: string
  notes: string
  tags: string[]
  collections: string[]
  printStatus: string
  printNotes: string
  coverFileId?: number
  coverIcon?: string
}
export type Project = ProjectFields & {
  id: number
  libraryId: number
  fileCount: number
  formats?: string[]
  previewFileId?: number
  matchedFiles?: string[]
}
export type CatalogFile = {
  id: number
  path: string
  kind: string
  bytes: number
  label: string
  modified: string
  missing: boolean
  trackVersions: boolean
}
export type ProjectDetail = { project: Project; files: CatalogFile[] }
export type Mesh = { vertices: number[]; indices?: number[]; matrix: number[]; color?: string }
export type Plate = { name: string; thumbnail?: string; meshes: Mesh[]; placed?: boolean; approximate?: boolean; canSimplify?: boolean }
export type PrintSettings = {
  printer?: string
  process?: string
  nozzleDiameters?: number[]
  layerHeight?: number
  firstLayerHeight?: number
  infill?: number
  infillPattern?: string
  supports?: boolean
  supportType?: string
  bedType?: string
  filaments?: {
    slot: number
    profile?: string
    material?: string
    color?: string
    nozzle?: number
    firstNozzle?: number
    bed?: number
    firstBed?: number
  }[]
}
export type Preview = { plates: Plate[]; activePlate: number; units: string; cover?: string; notice?: string; printSettings?: PrintSettings }

export const fileURL = (id: number, action: 'image' | 'download' | 'preview' | 'instructions' | 'model', revision?: string) =>
  `/api/files/${id}/${action}${revision ? `?revision=${encodeURIComponent(revision)}` : ''}`
export const isImage = (file: CatalogFile) => ['png', 'jpg', 'jpeg', 'gif', 'webp'].includes(file.kind)
export const isImagePreview = (file: CatalogFile) => isImage(file) || file.kind === 'sc'
export const isInstructions = (file: CatalogFile) => ['md', 'txt', 'markdown'].includes(file.kind)
export const isModel = (file: CatalogFile) => ['3mf', 'stl', 'obj', 'glb'].includes(file.kind)
export const hasThumbnail = (file: CatalogFile) => !file.missing && (isImagePreview(file) || file.kind === '3mf' || file.kind === 'stl')

export async function api<T>(path: string, options?: RequestInit): Promise<T> {
  const response = await fetch(path, options)
  if (!response.ok) {
    if (response.headers.get('content-type')?.includes('json')) {
      const body = await response.json()
      throw new Error(body.detail || body.title || response.statusText)
    }
    throw new Error((await response.text()).trim() || response.statusText)
  }
  const text = await response.text()
  return (text ? JSON.parse(text) : undefined) as T
}

export function send<T>(path: string, body: unknown, method = 'POST') {
  return api<T>(path, {
    method,
    body: JSON.stringify(body),
    headers: { 'Content-Type': 'application/json' },
  })
}
