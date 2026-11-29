import { Alert, Button, Card, Group, Loader, Modal, Stack, Text, Title } from '@mantine/core'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api } from './api'
import { formatFileSize } from './file-size'

type TrashedFile = { token: string; path: string; bytes: number; replaced: boolean; trashedAt: string }

export function FileTrash({ projectId, writable }: { projectId: number; writable: boolean }) {
  const client = useQueryClient()
  const [open, setOpen] = useState(false)
  const [page, setPage] = useState(0)
  const [deleting, setDeleting] = useState<TrashedFile>()
  const [restored, setRestored] = useState<string>()
  const endpoint = `/api/projects/${projectId}/trash`
  const key = ['file-trash', projectId]
  const trash = useQuery({
    queryKey: [...key, page],
    queryFn: ({ signal }) => api<TrashedFile[]>(`${endpoint}?offset=${page * 100}`, { signal }),
    enabled: open,
  })
  const refresh = async () => {
    if (page > 0 && trash.data?.length === 1) setPage(page - 1)
    await Promise.all([
      client.invalidateQueries({ queryKey: key }),
      client.invalidateQueries({ queryKey: ['project', projectId] }),
      client.invalidateQueries({ queryKey: ['projects'] }),
    ])
  }
  const restore = useMutation({
    mutationFn: (token: string) => api<{ path: string }>(`${endpoint}/${token}/restore`, { method: 'POST' }),
    onSuccess: async ({ path }) => {
      setRestored(path)
      await refresh()
    },
  })
  const remove = useMutation({
    mutationFn: (token: string) => api<void>(`${endpoint}/${token}`, { method: 'DELETE' }),
    onSuccess: async () => {
      setDeleting(undefined)
      await refresh()
    },
  })
  return (
    <Card withBorder>
      <details onToggle={(event) => setOpen(event.currentTarget.open)}>
        <summary><Title order={2} size="h3" display="inline">File trash</Title></summary>
        {open && <Stack gap="sm" mt="sm">
          <Text size="sm" c="dimmed">If the original path is occupied, Meshara restores the file to a separate folder in the project.</Text>
          {trash.isPending && <Loader size="sm" aria-label="Loading file trash" />}
          {trash.error && <Alert color="red">{trash.error.message}</Alert>}
          {restore.error && <Alert color="red">{restore.error.message}</Alert>}
          {restored && <Alert color="teal">Restored {restored}</Alert>}
          {trash.data?.length === 0 && <Text size="sm" c="dimmed">File trash is empty.</Text>}
          {trash.data?.map((file) => (
            <Group key={file.token} justify="space-between" wrap="wrap">
              <div>
                <Text className="file-path" size="sm" fw={600}>{file.path}</Text>
                <Text size="xs" c="dimmed">{file.replaced ? 'Previous revision' : 'Deleted'} · {formatFileSize(file.bytes)} · {new Date(file.trashedAt).toLocaleString()}</Text>
              </div>
              {writable && <Group gap="xs">
                <Button size="compact-sm" variant="light" disabled={restore.isPending || remove.isPending}
                  onClick={() => { setRestored(undefined); restore.mutate(file.token) }}>Restore</Button>
                <Button size="compact-sm" variant="subtle" color="red" disabled={restore.isPending || remove.isPending}
                  onClick={() => { remove.reset(); setDeleting(file) }}>Delete permanently</Button>
              </Group>}
            </Group>
          ))}
          {(page > 0 || trash.data?.length === 100) && <Group>
            <Button variant="default" disabled={page === 0} onClick={() => setPage(page - 1)}>Previous</Button>
            <Button variant="default" disabled={trash.data?.length !== 100} onClick={() => setPage(page + 1)}>Next</Button>
          </Group>}
        </Stack>}
      </details>
      {deleting && <Modal opened title="Delete from file trash" onClose={() => { if (!remove.isPending) setDeleting(undefined) }}>
        <Stack>
          <Text size="sm">Permanently remove the stored revision of {deleting.path} from disk?</Text>
          {remove.error && <Alert color="red">{remove.error.message}</Alert>}
          <Group justify="flex-end">
            <Button variant="default" disabled={remove.isPending} onClick={() => setDeleting(undefined)}>Cancel</Button>
            <Button color="red" loading={remove.isPending} onClick={() => remove.mutate(deleting.token)}>Delete permanently</Button>
          </Group>
        </Stack>
      </Modal>}
    </Card>
  )
}
