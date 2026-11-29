import { Alert, Badge, Button, Card, Group, Loader, Modal, Select, Stack, Text, Textarea, TextInput, Title } from '@mantine/core'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api, fileURL, isModel, send, type CatalogFile, type PrintSettings } from './api'
import { PrintSettingsPanel } from './PrintSettings'
import { formatFileSize } from './file-size'

type PrintRun = {
  id: number
  fileId?: number
  versionToken?: string
  filePath: string
  fileModified: string
  fileBytes: number
  printedAt: string
  outcome: 'success' | 'failed' | 'partial'
  printer: string
  filament: string
  notes: string
  slicerSettings?: PrintSettings
}

const outcomes = { success: 'Successful', failed: 'Failed', partial: 'Partial' }
const outcomeOptions = Object.entries(outcomes).map(([value, label]) => ({ value, label }))

export function PrintHistory({ projectId, files, canEdit }: { projectId: number; files: CatalogFile[]; canEdit: boolean }) {
  const [adding, setAdding] = useState(false)
  const [removing, setRemoving] = useState<PrintRun>()
  const [page, setPage] = useState(0)
  const client = useQueryClient()
  const key = ['print-history', projectId]
  const endpoint = `/api/projects/${projectId}/prints`
  const runs = useQuery({
    queryKey: [...key, page],
    queryFn: ({ signal }) => api<PrintRun[]>(`${endpoint}?offset=${page * 100}`, { signal }),
  })
  const remove = useMutation({
    mutationFn: (id: number) => api<void>(`${endpoint}/${id}`, { method: 'DELETE' }),
    onSuccess: async () => {
      if (runs.data?.length === 1 && page > 0) setPage(page - 1)
      await client.invalidateQueries({ queryKey: key })
      setRemoving(undefined)
    },
  })
  const printable = files.filter((file) => !file.missing && (isModel(file) || ['gcode', 'gco', 'bgcode', 'ctb', 'goo'].includes(file.kind)))
  return (
    <Card withBorder>
      <Stack gap="sm">
        <Group justify="space-between">
          <Title order={2} size="h3">Print history</Title>
          {canEdit && <Button variant="light" disabled={!printable.length} onClick={() => setAdding(true)}>Log print</Button>}
        </Group>
        {runs.isPending && <Loader size="sm" aria-label="Loading print history" />}
        {runs.isError && <Alert color="red">{runs.error.message}</Alert>}
        {runs.data?.length === 0 && <Text size="sm" c="dimmed">No prints logged.</Text>}
        {runs.data?.map((run) => (
          <Card key={run.id} withBorder padding="sm">
            <Stack gap={5}>
              <Group justify="space-between">
                <Group gap="xs">
                  <Badge color={run.outcome === 'success' ? 'teal' : run.outcome === 'failed' ? 'red' : 'yellow'}>{outcomes[run.outcome]}</Badge>
                  <Text size="sm">{new Date(run.printedAt).toLocaleString()}</Text>
                </Group>
                {canEdit && <Button variant="subtle" color="red" size="compact-xs" onClick={() => { remove.reset(); setRemoving(run) }}>Delete entry</Button>}
              </Group>
              <Text size="sm" fw={600} className="file-path">{run.filePath}</Text>
              <Text size="xs" c="dimmed">Revision {new Date(run.fileModified).toLocaleString()} · {formatFileSize(run.fileBytes)}</Text>
              {(run.printer || run.filament) && <Text size="sm">{[run.printer, run.filament].filter(Boolean).join(' · ')}</Text>}
              {run.notes && <Text size="sm" className="notes">{run.notes}</Text>}
              {run.slicerSettings && <PrintSettingsPanel settings={run.slicerSettings} />}
              {run.fileId && run.versionToken && <Group><Button component="a" variant="subtle" size="compact-sm"
                href={fileURL(run.fileId, 'download', run.versionToken)}>Download printed revision</Button></Group>}
            </Stack>
          </Card>
        ))}
        {(page > 0 || runs.data?.length === 100) && (
          <Group>
            <Button variant="default" disabled={page === 0} onClick={() => setPage(page - 1)}>Previous</Button>
            <Button variant="default" disabled={runs.data?.length !== 100} onClick={() => setPage(page + 1)}>Next</Button>
          </Group>
        )}
      </Stack>
      {adding && <LogPrint files={printable} endpoint={endpoint} close={() => setAdding(false)} saved={async () => {
        setPage(0)
        await client.invalidateQueries({ queryKey: key })
        setAdding(false)
      }} />}
      {removing && <Modal opened onClose={() => { if (!remove.isPending) setRemoving(undefined) }} title="Delete print entry">
        <Stack>
          <Text size="sm">Permanently delete this print history entry for {removing.filePath}?</Text>
          {remove.isError && <Alert color="red">{remove.error.message}</Alert>}
          <Group justify="flex-end">
            <Button variant="default" disabled={remove.isPending} onClick={() => setRemoving(undefined)}>Cancel</Button>
            <Button color="red" loading={remove.isPending} onClick={() => remove.mutate(removing.id)}>Delete entry</Button>
          </Group>
        </Stack>
      </Modal>}
    </Card>
  )
}

function LogPrint({ files, endpoint, close, saved }: {
  files: CatalogFile[]; endpoint: string; close: () => void; saved: () => Promise<void>
}) {
  const [fileId, setFileId] = useState<string | null>(files.length === 1 ? String(files[0].id) : null)
  const [outcome, setOutcome] = useState('success')
  const [printedAt, setPrintedAt] = useState(() => {
    const now = new Date()
    return new Date(now.getTime() - now.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
  })
  const [printer, setPrinter] = useState('')
  const [filament, setFilament] = useState('')
  const [notes, setNotes] = useState('')
  const file = files.find((candidate) => String(candidate.id) === fileId)
  const save = useMutation({
    mutationFn: (selected: CatalogFile) => send<PrintRun>(endpoint, {
      fileId: selected.id, fileModified: selected.modified, fileBytes: selected.bytes,
      printedAt: new Date(printedAt).toISOString(), outcome, printer, filament, notes,
    }),
    onSuccess: saved,
  })
  return (
    <Modal opened onClose={() => { if (!save.isPending) close() }} title="Log print">
      <form onSubmit={(event) => { event.preventDefault(); if (file && printedAt) save.mutate(file) }}>
        <Stack>
          <Select label="Printed file" searchable required value={fileId} onChange={setFileId}
            data={files.map((item) => ({ value: String(item.id), label: item.label || item.path }))} />
          <TextInput label="Printed at" type="datetime-local" required value={printedAt} onChange={(event) => setPrintedAt(event.currentTarget.value)} />
          <Select label="Outcome" data={outcomeOptions} allowDeselect={false} value={outcome} onChange={(value) => { if (value) setOutcome(value) }} />
          <TextInput label="Printer" value={printer} maxLength={240} onChange={(event) => setPrinter(event.currentTarget.value)} />
          <TextInput label="Filament" value={filament} maxLength={240} onChange={(event) => setFilament(event.currentTarget.value)} />
          <Textarea label="Notes" value={notes} maxLength={20_000} onChange={(event) => setNotes(event.currentTarget.value)} />
          {save.isError && <Alert color="red">{save.error.message}</Alert>}
          <Group justify="flex-end"><Button type="submit" disabled={!file} loading={save.isPending}>Save print</Button></Group>
        </Stack>
      </form>
    </Modal>
  )
}
