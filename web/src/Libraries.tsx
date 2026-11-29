import { Alert, Button, Card, Checkbox, Group, Loader, Modal, Progress, Stack, Text, TextInput, Title } from '@mantine/core'
import { IconArrowUp, IconChevronRight, IconFolder, IconFolderOpen, IconTrash, IconUpload } from '@tabler/icons-react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { useEffect, useState } from 'react'
import { useAccount } from './Account'
import { api, send, type Job, type Library } from './api'

export function Libraries() {
  const client = useQueryClient()
  const admin = useAccount().role === 'admin'
  const [name, setName] = useState('')
  const [root, setRoot] = useState<string | null>(null)
  const [browsing, setBrowsing] = useState(false)
  const [readOnly, setReadOnly] = useState(true)
  const libraries = useQuery({
    queryKey: ['libraries'],
    queryFn: ({ signal }) => api<{ libraries: Library[] }>('/api/libraries', { signal }),
  })
  const add = useMutation({
    mutationFn: (directory: string) => send<Library>('/api/libraries', { name, root: directory, readOnly }),
    onSuccess: () => {
      setName('')
      setRoot(null)
      void client.invalidateQueries({ queryKey: ['libraries'] })
    },
  })
  return (
    <Stack gap="lg">
      <Title order={1}>Libraries</Title>
      {libraries.isError && <Alert color="red">{libraries.error.message}</Alert>}
      {libraries.isSuccess && libraries.data.libraries.length === 0 && !admin && <Text c="dimmed">No libraries have been added yet.</Text>}
      {libraries.data?.libraries.map((library) => <LibraryCard key={library.id} library={library} admin={admin} />)}
      {admin && <Card withBorder padding="lg">
        <form onSubmit={(event) => { event.preventDefault(); if (root !== null) add.mutate(root) }}>
          <Stack>
            <Title order={2} size="h3">Add a library</Title>
            <TextInput label="Name" value={name} onChange={(event) => setName(event.currentTarget.value)} required />
            <Group align="flex-end" wrap="nowrap">
              <TextInput label="Library folder" placeholder="Choose a folder" value={root === '.' ? 'Library root' : (root ?? '')} readOnly flex={1} />
              <Button variant="default" leftSection={<IconFolderOpen size={18} />} onClick={() => setBrowsing(true)}>Browse</Button>
            </Group>
            <Checkbox label="Read-only library" checked={readOnly} onChange={(event) => setReadOnly(event.currentTarget.checked)} />
            {add.isError && <Alert color="red">{add.error.message}</Alert>}
            <Group><Button type="submit" disabled={root === null} loading={add.isPending}>Add library</Button></Group>
          </Stack>
        </form>
      </Card>}
      {admin && browsing && (
        <DirectoryPicker initial={root ?? '.'} onClose={() => setBrowsing(false)} onSelect={(path) => {
          setRoot(path)
          if (!name.trim() && path !== '.') setName(path.split('/').at(-1) ?? '')
          setBrowsing(false)
        }} />
      )}
    </Stack>
  )
}

function DirectoryPicker({ initial, onClose, onSelect }: { initial: string; onClose: () => void; onSelect: (path: string) => void }) {
  const [path, setPath] = useState(initial)
  const directory = useQuery({
    queryKey: ['library-directories', path],
    queryFn: ({ signal }) => api<{ path: string; directories: string[] }>(`/api/library-directories?path=${encodeURIComponent(path)}`, { signal }),
    retry: false,
    staleTime: 0,
    gcTime: 0,
  })
  return (
    <Modal opened onClose={onClose} title="Choose a library folder">
      <Stack>
        <Group justify="space-between" wrap="nowrap">
          <Text className="file-path" size="sm" fw={600}>Library root{path === '.' ? '' : ` / ${path.replaceAll('/', ' / ')}`}</Text>
          <Button variant="default" size="xs" disabled={path === '.'} leftSection={<IconArrowUp size={16} />}
            onClick={() => setPath(path.split('/').slice(0, -1).join('/') || '.')}>Up</Button>
        </Group>
        {directory.isPending && <Loader size="sm" aria-label="Loading folders" />}
        {directory.isError && <Alert color="red">{directory.error.message}</Alert>}
        {directory.isSuccess && (
          directory.data.directories.length ? (
            <Stack className="directory-list" gap={2}>
              {directory.data.directories.map((name) => (
                <Button key={name} variant="subtle" fullWidth justify="space-between" title={name}
                  leftSection={<IconFolder size={18} />} rightSection={<IconChevronRight size={16} />}
                  onClick={() => setPath(path === '.' ? name : `${path}/${name}`)}>{name}</Button>
              ))}
            </Stack>
          ) : <Text size="sm" c="dimmed">This folder has no subfolders.</Text>
        )}
        <Group justify="flex-end">
          <Button variant="default" onClick={onClose}>Cancel</Button>
          <Button disabled={!directory.isSuccess || directory.isFetching} onClick={() => { if (directory.data) onSelect(directory.data.path) }}>
            Use this folder
          </Button>
        </Group>
      </Stack>
    </Modal>
  )
}

function LibraryCard({ library, admin }: { library: Library; admin: boolean }) {
  const client = useQueryClient()
  const [confirmDelete, setConfirmDelete] = useState(false)
  const libraryPath = `/api/libraries/${library.id}`
  const endpoint = `${libraryPath}/scan`
  const key = ['scan', library.id]
  const job = useQuery({
    queryKey: key,
    queryFn: ({ signal }) => api<Job>(endpoint, { signal }),
    refetchInterval: (query) => query.state.data?.status === 'running' ? 900 : 5000,
  })
  const scan = useMutation({
    mutationFn: () => send<Job>(endpoint, {}),
    onSuccess: (next) => client.setQueryData(key, next),
  })
  const access = useMutation({
    mutationFn: (readOnly: boolean) => send<Library>(libraryPath, { readOnly }, 'PATCH'),
    onSuccess: (updated) => {
      client.setQueryData<{ libraries: Library[] }>(['libraries'], (current) =>
        current && { libraries: current.libraries.map((item) => item.id === updated.id ? updated : item) },
      )
      void client.invalidateQueries({ queryKey: ['libraries'] })
    },
  })
  const remove = useMutation({
    mutationFn: () => api<void>(libraryPath, { method: 'DELETE' }),
    onSuccess: () => {
      setConfirmDelete(false)
      client.setQueryData<{ libraries: Library[] }>(['libraries'], (current) =>
        current && { libraries: current.libraries.filter((item) => item.id !== library.id) },
      )
      void client.invalidateQueries({ queryKey: ['libraries'] })
      void client.invalidateQueries({ queryKey: ['projects'] })
      void client.invalidateQueries({ queryKey: ['project'] })
    },
  })
  const closeDelete = () => {
    if (remove.isPending) return
    setConfirmDelete(false)
    remove.reset()
  }
  const scanStatus = job.data?.status
  const scanStarted = job.data?.started
  useEffect(() => {
    if (scanStatus === 'finished') void client.invalidateQueries({ queryKey: ['projects'] })
  }, [scanStatus, scanStarted, client])
  return (
    <Card withBorder padding="lg">
      <Stack>
        <Group justify="space-between">
          <div>
            <Title order={2} size="h3">{library.name}</Title>
            <Text c="dimmed" size="sm">{library.readOnly ? 'Read-only' : 'Writable'}</Text>
            {library.folder && (
              <Text c="dimmed" size="sm" className="file-path">
                Folder: {library.folder === '.' ? 'Library root' : library.folder}
              </Text>
            )}
          </div>
          {admin && (
            <Group gap="xs">
              <Button loading={scan.isPending || scanStatus === 'running'} onClick={() => scan.mutate()}>Scan library</Button>
              {library.readOnly ? (
                <Button variant="light" loading={access.isPending} onClick={() => access.mutate(false)}>Enable uploads</Button>
              ) : (
                <>
                  <Button renderRoot={(props) => <Link {...props} to="/import" search={{ library: String(library.id) }} />} variant="light"
                    leftSection={<IconUpload size={17} />}>Import</Button>
                  <Button variant="default" loading={access.isPending} onClick={() => access.mutate(true)}>Make read-only</Button>
                </>
              )}
              <Button variant="subtle" color="red" leftSection={<IconTrash size={17} />} onClick={() => setConfirmDelete(true)}>
                Delete library
              </Button>
            </Group>
          )}
        </Group>
        {scanStatus === 'running' && <Progress animated value={100} aria-label="Scanning library" />}
        {job.data && scanStatus !== 'idle' && <Text size="sm" role="status">{job.data.checked.toLocaleString()} files checked · {scanStatus}</Text>}
        {scanStatus === 'finished' && job.data?.visibleProjects !== undefined && (
          <Text size="sm" c="dimmed">
            {job.data.visibleProjects.toLocaleString()} {job.data.visibleProjects === 1 ? 'project' : 'projects'} in catalog
            {!!job.data.deletedProjects && ` · ${job.data.deletedProjects.toLocaleString()} deleted ${job.data.deletedProjects === 1 ? 'project' : 'projects'} hidden`}
          </Text>
        )}
        {job.data?.detail && <Alert color="red">{job.data.detail}</Alert>}
        {job.isError && <Alert color="red">{job.error.message}</Alert>}
        {scan.isError && <Alert color="red">{scan.error.message}</Alert>}
        {access.isError && <Alert color="red">{access.error.message}</Alert>}
      </Stack>
      {admin && (
        <Modal opened={confirmDelete} onClose={closeDelete} title="Delete library">
          <Stack>
            <Text size="sm">Delete <Text span inherit fw={700}>{library.name}</Text> and its catalog entries, including project notes, tags, and scan history? The original files will stay on disk.</Text>
            {remove.isError && <Alert color="red">{remove.error.message}</Alert>}
            <Group justify="flex-end">
              <Button variant="default" data-autofocus disabled={remove.isPending} onClick={closeDelete}>Cancel</Button>
              <Button color="red" loading={remove.isPending} onClick={() => remove.mutate()}>Delete library</Button>
            </Group>
          </Stack>
        </Modal>
      )}
    </Card>
  )
}

