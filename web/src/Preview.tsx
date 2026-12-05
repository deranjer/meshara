import { Alert, Button, Group, Loader, Select, Stack, Switch, Text, Title, useComputedColorScheme } from '@mantine/core'
import { useLocalStorage } from '@mantine/hooks'
import { IconArrowLeft, IconDownload, IconMaximize, IconRuler2, IconSettings } from '@tabler/icons-react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import { api, fileURL, isImagePreview, isInstructions, type CatalogFile, type Plate, type Preview, type ProjectDetail } from './api'
import { useBuildPlates } from './BuildPlates'
import { PrintSettingsPanel } from './PrintSettings'
import type { MeasurementPoint, mountViewer } from './viewer-engine.mjs'

export function FullPagePreview({ projectId, fileId, initialPlate, revision }: { projectId: string; fileId: string; initialPlate?: number; revision?: string }) {
  const id = Number(projectId)
  const detail = useQuery({
    queryKey: ['project', id],
    queryFn: ({ signal }) => api<ProjectDetail>(`/api/projects/${id}`, { signal }),
    enabled: Number.isSafeInteger(id) && id > 0,
  })
  const file = detail.data?.files.find((item) => item.id === Number(fileId) && (!item.missing || revision))
  return (
    <Stack gap="sm" className="full-page-preview">
      <Group justify="space-between">
        <Group gap="sm">
          <Button renderRoot={(props) => <Link {...props} to="/projects/$id" params={{ id: projectId }} />} variant="default"
            leftSection={<IconArrowLeft size={17} />}>Back to project</Button>
          {file && <Title order={1} size="h4" className="file-path">{file.label || file.path}{revision && ' · Saved revision'}</Title>}
        </Group>
        {file && <Button component="a" href={fileURL(file.id, 'download', revision)} variant="light"
          leftSection={<IconDownload size={16} />}>Download original</Button>}
      </Group>
      {detail.isPending && detail.fetchStatus !== 'idle' && <Loader aria-label="Loading file" />}
      {detail.isError && <Alert color="red">{detail.error.message}</Alert>}
      {(detail.isSuccess || detail.fetchStatus === 'idle' && detail.isPending) && !file && <Alert color="red">This file is unavailable in the project.</Alert>}
      {file && (isImagePreview(file) ? <ImagePreview file={file} revision={revision} /> :
        isInstructions(file) ? <InlineInstructions file={file} revision={revision} /> :
        <FilePreview projectId={projectId} file={file} initialPlate={initialPlate} revision={revision} fullPage />)}
    </Stack>
  )
}

export function ImagePreview({ file, revision }: { file: CatalogFile; revision?: string }) {
  const [failed, setFailed] = useState<string>()
  const source = fileURL(file.id, 'image', revision)
  if (failed === source) {
    return <Alert color="yellow" title="Preview unavailable">
      {file.kind === 'sc' ? 'This SolidCraft file has no usable embedded thumbnail.' : 'This image could not be loaded.'}
    </Alert>
  }
  return <img className="embedded-cover" src={source} alt={file.label || file.path} onError={() => setFailed(source)} />
}

export function InlineInstructions({ file, revision, collapsible = false }: { file: CatalogFile; revision?: string; collapsible?: boolean }) {
  const [open, setOpen] = useState(!collapsible)
  const instructions = useQuery({
    queryKey: ['instructions', file.id, file.modified, file.bytes, revision],
    queryFn: ({ signal }) => api<{ text: string; html?: string }>(fileURL(file.id, 'instructions', revision), { signal }),
    enabled: open,
    retry: false,
  })
  const content = !open ? null : instructions.isPending ? <Loader size="sm" aria-label="Loading instructions" /> :
    instructions.isError ? <Alert color="yellow">{instructions.error.message}</Alert> :
      instructions.data.html ? <div className="instruction-markdown" dangerouslySetInnerHTML={{ __html: instructions.data.html }} /> :
      <Text component="pre" size="sm" style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', fontFamily: 'inherit' }}>
        {instructions.data.text || 'This file is empty.'}
      </Text>
  return collapsible ? <details onToggle={(event) => setOpen(event.currentTarget.open)}>
    <summary className="file-path">{file.label || file.path}</summary>{content}
  </details> : content
}

export function FilePreview({ file, projectId, initialPlate, revision, fullPage = false }: {
  file: CatalogFile; projectId: string; initialPlate?: number; revision?: string; fullPage?: boolean
}) {
  const [selection, setSelected] = useState(initialPlate ?? 0)
  const [simplified, setSimplified] = useState(false)
  const preview = useQuery({
    queryKey: ['preview', file.id, file.modified, file.bytes, selection, simplified, revision],
    queryFn: async ({ signal }) => {
      const kind = file.kind
      if (kind === 'obj' || kind === 'glb') {
        const { loadModelPreview } = await import('./model-preview.mjs')
        return loadModelPreview(fileURL(file.id, 'model', revision), kind, signal)
      }
      const query = new URLSearchParams({ plate: String(selection) })
      if (simplified) query.set('simplified', '1')
      if (revision) query.set('revision', revision)
      return api<Preview>(`${fileURL(file.id, 'preview')}?${query}`, { signal })
    },
    placeholderData: keepPreviousData,
    retry: false,
    gcTime: 0,
  })
  const selected = preview.isPlaceholderData ? selection : preview.data?.activePlate ?? selection
  const fullPageButton = !fullPage && (
    <Button renderRoot={(props) => <Link {...props} to="/projects/$id/preview/$fileId"
      params={{ id: projectId, fileId: String(file.id) }} search={{ plate: selected || undefined, revision }} />}
      variant="default" size="compact-sm" leftSection={<IconMaximize size={16} />}>Full page</Button>
  )
  if (preview.isPending) return <Group justify="space-between"><Loader size="sm" aria-label="Loading preview" />{fullPageButton}</Group>
  if (preview.isError) return <Alert color="red" title="Preview unavailable">{preview.error.message}</Alert>
  const { plates, notice, units, cover, printSettings } = preview.data
  const plate = plates[selected]
  const fallbackImage = plate?.placed ? plate.thumbnail : cover
  return (
    <Stack gap="sm">
      {notice && !preview.isPlaceholderData && <Alert color="yellow">{notice}</Alert>}
      {(fullPageButton || plates.length > 1 || plate?.placed) && (
        <Group justify="space-between" align="flex-start">
          {(plates.length > 1 || plate?.placed) && (
            <Group gap="xs" role="group" aria-label="Plates in this file">
              {plates.map((entry, index) => (
                <button key={index} className="plate-button" aria-pressed={selected === index} onClick={() => {
                  if (index !== selected) { setSelected(index); setSimplified(false) }
                }}>
                  {entry.thumbnail && <img alt="" src={entry.thumbnail} />}
                  {entry.name}
                </button>
              ))}
            </Group>
          )}
          {fullPageButton}
        </Group>
      )}
      {!preview.isPlaceholderData && (plate?.canSimplify || simplified) && (
        <Group><Button variant="light" onClick={() => setSimplified(!simplified)}>
          {simplified ? 'Return to standard preview' : 'Load simplified 3D'}
        </Button></Group>
      )}
      {preview.isPlaceholderData ? <Loader size="sm" aria-label="Loading plate preview" /> :
        plate?.meshes.length ? <Geometry key={selected} plate={plate} units={units} /> : (
        <>
          {fallbackImage && <img className="embedded-cover" src={fallbackImage} alt={plate?.name || 'Embedded cover'} />}
          {plate && !notice && <Text c="dimmed" size="sm">No geometry on this plate.</Text>}
        </>
      )}
      {printSettings && <PrintSettingsPanel settings={printSettings} />}
    </Stack>
  )
}

function Geometry({ plate, units }: { plate: Plate; units: string }) {
  const element = useRef<HTMLDivElement>(null)
  const [viewer, setViewer] = useState<ReturnType<typeof mountViewer>>()
  const [error, setError] = useState(false)
  const [measuring, setMeasuring] = useState(false)
  const [snapping, setSnapping] = useState(true)
  const [points, setPoints] = useState<MeasurementPoint[]>([])
  const [presets] = useBuildPlates()
  const [presetId, setPresetId] = useLocalStorage({ key: 'meshara-active-plate', defaultValue: 'default' })
  const [showPlate, setShowPlate] = useLocalStorage({ key: 'meshara-show-plate', defaultValue: true })
  const preset = presets.find((item) => item.id === presetId) ?? presets[0]
  const dark = useComputedColorScheme('light') === 'dark'
  const format = (value: number) => value.toLocaleString(undefined, { maximumFractionDigits: 2 })
  useEffect(() => {
    let cancelled = false
    let context: ReturnType<typeof mountViewer> | undefined
    setViewer(undefined)
    setError(false)
    void import('./viewer-engine.mjs').then(({ mountViewer }) => {
      if (cancelled || !element.current) return
      context = mountViewer(element.current, plate)
      setViewer(context)
    }).catch(() => { if (!cancelled) setError(true) })
    return () => { cancelled = true; context?.dispose() }
  }, [plate])
  useEffect(() => {
    viewer?.setBuildPlate(showPlate && units === 'mm' ? preset : undefined, dark)
  }, [viewer, showPlate, preset, dark, units])
  useEffect(() => {
    viewer?.measurement.setMode(measuring, snapping, setPoints)
  }, [viewer, measuring, snapping])
  const delta = points.length === 2 ? points[1].point.map((value, index) => value - points[0].point[index]) : undefined
  return (
    <>
      {error && <Alert color="red">The 3D viewer could not start. Check that WebGL is enabled.</Alert>}
      <Group gap="sm" align="flex-end">
        {units === 'mm' && <><Select label="Build plate preset" size="xs" w={260} maw="100%" disabled={!presets.length}
          placeholder="No build plate presets" value={preset?.id ?? null} allowDeselect={false}
          data={presets.map((item) => ({ value: item.id, label: `${item.name} · ${item.width} × ${item.depth} mm` }))}
          onChange={(id) => { if (id) setPresetId(id) }} />
        <Switch label="Show build plate" mb={5} checked={showPlate && !!preset} disabled={!preset}
          onChange={(event) => setShowPlate(event.currentTarget.checked)} />
        <Button component={Link} to="/settings" variant="subtle" size="compact-sm" mb={2}
          leftSection={<IconSettings size={16} />}>Plate settings</Button></>}
        {viewer && !plate.approximate && (
          <Button variant={measuring ? 'filled' : 'default'} size="xs" leftSection={<IconRuler2 size={16} />}
            aria-pressed={measuring} onClick={() => setMeasuring((active) => !active)}>Measure</Button>
        )}
      </Group>
      {measuring && viewer && (
        <Group justify="space-between" align="center" gap="sm">
          <div role="status">
            {delta ? (
              <>
                <Text fw={650}>{format(Math.hypot(...delta))} {units}</Text>
                <Text size="xs" c="dimmed">
                  {delta.map((value, index) => `Δ${'XYZ'[index]} ${format(value)}`).join(' · ')} · {points.map((item) => item.source).join(' → ')}
                </Text>
              </>
            ) : <Text size="sm">{points.length ? `Select the second point · first point on ${points[0].source}` : 'Select two points on the model.'}</Text>}
          </div>
          <Group gap="sm">
            <Switch label="Snap to edges and vertices" checked={snapping} onChange={(event) => setSnapping(event.currentTarget.checked)} />
            <Button variant="default" size="compact-sm" disabled={!points.length} onClick={viewer.measurement.clear}>Clear</Button>
          </Group>
        </Group>
      )}
      <div ref={element} className="geometry-viewer" hidden={error} />
      {viewer && (
        <Stack gap="xs">
          <Group justify="space-between">
            <Text size="sm" c="dimmed">
              {viewer.dimensions.map(format).join(' × ')} {units}
              {' · '}{viewer.triangles.toLocaleString()} triangles
            </Text>
            <Button variant="subtle" size="compact-sm" onClick={viewer.reset}>Reset view</Button>
          </Group>
          <Text size="xs" c="dimmed">
            {['X', 'Y', 'Z'].map((axis, index) => `${axis} ${format(viewer.minimum[index])} to ${format(viewer.maximum[index])}`).join(' · ')} {units}
          </Text>
        </Stack>
      )}
    </>
  )
}
