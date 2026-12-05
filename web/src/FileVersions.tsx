import { Alert, Badge, Button, Group, Loader, Modal, Stack, Switch, Text } from '@mantine/core'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { useState } from 'react'
import { api, fileURL, isImagePreview, isInstructions, isModel, send, type CatalogFile } from './api'
import { formatFileSize } from './file-size'

type Version = { token: string; bytes: number; modified: string; archivedAt: string; note: string }
type History = { tracking: boolean; note: string; savedSize: number; versions: Version[] }

export function FileVersions({ file, projectId, writable, close }: {
  file: CatalogFile; projectId: number; writable: boolean; close: () => void
}) {
  const client = useQueryClient()
  const [page, setPage] = useState(0)
  const [pruning, setPruning] = useState<Version>()
  const [restored, setRestored] = useState(false)
  const key = ['file-versions', file.id]
  const endpoint = `/api/files/${file.id}/versions`
  const history = useQuery({
    queryKey: [...key, page],
    queryFn: ({ signal }) => api<History>(`${endpoint}?offset=${page * 100}`, { signal }),
  })
  const refresh = async () => {
    await Promise.all([
      client.invalidateQueries({ queryKey: key }),
      client.invalidateQueries({ queryKey: ['project', projectId] }),
      client.invalidateQueries({ queryKey: ['projects'] }),
      client.invalidateQueries({ queryKey: ['print-history', projectId] }),
    ])
  }
  const toggle = useMutation({
    mutationFn: (tracking: boolean) => send<void>(endpoint, { tracking }, 'PATCH'),
    onSuccess: refresh,
  })
  const restore = useMutation({
    mutationFn: (version: Version) => api<void>(`${endpoint}/${version.token}/restore`, { method: 'POST' }),
    onSuccess: async () => {
      setPage(0)
      setRestored(true)
      await refresh()
    },
  })
  const prune = useMutation({
    mutationFn: (version: Version) => api<void>(`${endpoint}/${version.token}`, { method: 'DELETE' }),
    onSuccess: async () => {
      if (page > 0 && history.data?.versions.length === 1) setPage(page - 1)
      setPruning(undefined)
      await refresh()
    },
  })
  const busy = toggle.isPending || restore.isPending || prune.isPending
  const failure = toggle.error || restore.error || prune.error
  const previewable = isModel(file) || isImagePreview(file) || isInstructions(file)
  return (
    <Modal opened title="Version history" size="lg" onClose={() => { if (!busy) close() }}>
      <Stack>
        <Text className="file-path" fw={650}>{file.label || file.path}</Text>
        {history.isPending && <Loader size="sm" aria-label="Loading version history" />}
        {history.error && <Alert color="red">{history.error.message}</Alert>}
        {failure && <Alert color="red">{failure.message}</Alert>}
        {restored && <Alert color="teal">The selected revision is now active.</Alert>}
        {history.data && (
          <>
            {writable && <Switch label="Track versions" checked={history.data.tracking} disabled={busy}
              description="Keep previous revisions when you replace this file through Meshara."
              onChange={(event) => toggle.mutate(event.currentTarget.checked)} />}
            <Text size="sm" c="dimmed">{formatFileSize(history.data.savedSize)} used by saved revisions</Text>
            <Stack gap={4}>
              <Group gap="xs">
                <Badge color={file.missing ? 'gray' : 'teal'}>{file.missing ? 'Active file missing' : 'Active revision'}</Badge>
                {!file.missing && <Text size="sm">{new Date(file.modified).toLocaleString()} · {formatFileSize(file.bytes)}</Text>}
              </Group>
              {history.data.note && <Text size="sm" className="notes">{history.data.note}</Text>}
            </Stack>
            {history.data.versions.length === 0 && <Text size="sm" c="dimmed">No saved revisions.</Text>}
            {history.data.versions.map((version) => (
              <Stack key={version.token} gap={4} className="file-row">
                <Text size="sm" fw={550}>{new Date(version.modified).toLocaleString()} · {formatFileSize(version.bytes)}</Text>
                <Text size="xs" c="dimmed">Archived {new Date(version.archivedAt).toLocaleString()}</Text>
                {version.note && <Text size="sm" className="notes">{version.note}</Text>}
                {pruning?.token === version.token ? (
                  <Group gap="xs">
                    <Text size="sm">Permanently remove this saved revision?</Text>
                    <Button size="compact-sm" variant="default" onClick={() => setPruning(undefined)} disabled={busy}>Cancel</Button>
                    <Button size="compact-sm" color="red" onClick={() => prune.mutate(version)} loading={prune.isPending}>Delete revision</Button>
                  </Group>
                ) : (
                  <Group gap="xs">
                    {previewable && <Button variant="light" size="compact-sm" renderRoot={(props) => <Link {...props}
                      to="/projects/$id/preview/$fileId" params={{ id: String(projectId), fileId: String(file.id) }}
                      search={{ revision: version.token }} />}>Preview</Button>}
                    <Button component="a" href={fileURL(file.id, 'download', version.token)} variant="subtle" size="compact-sm">Download original</Button>
                    {writable && <>
                      <Button variant="default" size="compact-sm" disabled={busy}
                        onClick={() => { setRestored(false); restore.mutate(version) }}>Restore</Button>
                      <Button variant="subtle" size="compact-sm" color="red" disabled={busy}
                        onClick={() => { prune.reset(); setPruning(version) }}>Delete revision</Button>
                    </>}
                  </Group>
                )}
              </Stack>
            ))}
            {(page > 0 || history.data.versions.length === 100) && <Group>
              <Button variant="default" disabled={page === 0 || busy} onClick={() => setPage(page - 1)}>Previous</Button>
              <Button variant="default" disabled={history.data.versions.length !== 100 || busy} onClick={() => setPage(page + 1)}>Next</Button>
            </Group>}
          </>
        )}
      </Stack>
    </Modal>
  )
}
