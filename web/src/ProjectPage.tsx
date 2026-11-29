import {
  ActionIcon, Alert, Badge, Button, Card, FileInput, Group, Loader, Menu, Modal, Select,
  SimpleGrid, Stack, Text, Textarea, TextInput, Title,
} from '@mantine/core'
import { IconDots, IconDownload, IconEye, IconHistory, IconMaximize, IconPencil, IconPrinter, IconTrash, IconUpload } from '@tabler/icons-react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate } from '@tanstack/react-router'
import { useState } from 'react'
import { api, fileURL, hasThumbnail, isImage, isInstructions, isModel, send, type CatalogFile, type Library, type Project, type ProjectDetail, type ProjectFields } from './api'
import { FilePreview, InlineInstructions } from './Preview'
import { PrintHistory } from './PrintHistory'
import { FileTrash } from './FileTrash'
import { FileVersions } from './FileVersions'
import { FileThumbnail } from './FileThumbnail'
import { ImportFileList, reviewUpload, UploadDropzone } from './ImportPage'
import { formatFileSize } from './file-size'
import { PreviewPicker, ProjectMetadata, printStatusOptions } from './ProjectFields'

export function ProjectPage({ id, canEdit }: { id: number; canEdit: boolean }) {
  const [editing, setEditing] = useState(false)
  const [addingFiles, setAddingFiles] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const [selected, setSelected] = useState<CatalogFile>()
  const [editingFile, setEditingFile] = useState<CatalogFile>()
  const [versionFileId, setVersionFileId] = useState<number>()
  const [fileAction, setFileAction] = useState<{ file: CatalogFile; action: 'replace' | 'delete' }>()
  const detail = useQuery({
    queryKey: ['project', id],
    queryFn: ({ signal }) => api<ProjectDetail>(`/api/projects/${id}`, { signal }),
  })
  const libraries = useQuery({
    queryKey: ['libraries'],
    queryFn: ({ signal }) => api<{ libraries: Library[] }>('/api/libraries', { signal }),
    enabled: canEdit,
  })
  if (detail.isPending) return <Loader size="sm" aria-label="Loading project" />
  if (detail.isError) return <Alert color="red" title="Could not load project">{detail.error.message}</Alert>
  const { project, files } = detail.data
  const versionFile = files.find((file) => file.id === versionFileId)
  const images = files.filter((file) => !file.missing && isImage(file))
  const instructions = files.filter((file) => !file.missing && isInstructions(file))
  const writable = canEdit && libraries.data?.libraries.find((library) => library.id === project.libraryId)?.readOnly === false
  const printStatus = printStatusOptions.find((option) => option.value === project.printStatus)?.label
  return (
    <Stack gap="lg">
      <Group justify="space-between" align="flex-start">
        <Stack gap="xs">
          <Group gap="md">
            <Title order={1}>{project.title}</Title>
            {printStatus && (
              <Group gap={8} wrap="nowrap">
                <Text component="span" c="dimmed" lh={1}><IconPrinter size={19} aria-hidden /></Text>
                <div>
                  <Text size="xs" c="dimmed">Print status</Text>
                  <Text size="sm" fw={650}>{printStatus}</Text>
                </div>
              </Group>
            )}
          </Group>
          {project.creator && <Text c="dimmed">By {project.creator}</Text>}
          {!!(project.tags.length || project.collections.length) && (
            <Group gap="xs">
              {project.tags.map((tag) => <Badge key={tag} renderRoot={(props) => <Link {...props} to="/" search={{ tag }} />}
                className="catalog-filter-chip" aria-label={`Filter by tag ${tag}`} variant="light">{tag}</Badge>)}
              {project.collections.map((collection) => <Badge key={collection} renderRoot={(props) => <Link {...props} to="/" search={{ collection }} />}
                className="catalog-filter-chip" aria-label={`Filter by collection ${collection}`} variant="outline" color="gray">{collection}</Badge>)}
            </Group>
          )}
        </Stack>
        <Group gap="xs">
          {canEdit && (
            <>
              <Button variant="light" onClick={() => setEditing(true)}>Edit project</Button>
              <Button variant="subtle" color="red" disabled={!writable} leftSection={<IconTrash size={17} />}
                title={writable ? undefined : 'Project deletion requires a writable library'} onClick={() => setDeleting(true)}>Delete project</Button>
            </>
          )}
          <Button component="a" href={`/api/projects/${id}/download`} leftSection={<IconDownload size={17} />}>Project ZIP</Button>
        </Group>
      </Group>
      {(project.notes || project.printNotes || project.sourceUrl) && (
        <Card withBorder>
          <Stack gap="sm">
            {project.notes && <Text className="notes">{project.notes}</Text>}
            {project.printNotes && <div><Title order={2} size="h5">Print notes</Title><Text className="notes">{project.printNotes}</Text></div>}
            {project.sourceUrl && <Text component="a" c="teal" href={project.sourceUrl} target="_blank" rel="noreferrer">Project source</Text>}
          </Stack>
        </Card>
      )}
      {images.length > 0 && (
        <SimpleGrid cols={{ base: 2, sm: 3, md: 5 }}>
          {images.map((file) => (
            <button key={file.id} className="gallery-image" onClick={() => setSelected(file)}>
              <img alt={file.label || file.path} loading="lazy" src={fileURL(file.id, 'image')} />
            </button>
          ))}
        </SimpleGrid>
      )}
      {instructions.length > 0 && (
        <Card withBorder>
          <Stack gap="xs">
            <Title order={2} size="h3">Instructions</Title>
            {instructions.map((file) => <InlineInstructions key={file.id} file={file} collapsible />)}
          </Stack>
        </Card>
      )}
      <Card withBorder>
        <Stack gap={0}>
          <Group justify="space-between" mb="sm">
            <Title order={2} size="h3">Files</Title>
            {canEdit && <Button variant="light" disabled={!writable} leftSection={<IconUpload size={17} />}
              title={writable ? undefined : 'Adding files requires a writable library'} onClick={() => setAddingFiles(true)}>Add files</Button>}
          </Group>
          {files.map((file) => (
            <Group key={file.id} justify="space-between" className="file-row">
              <div>
                <Group wrap="nowrap" gap="sm">
                  <div className="file-thumbnail"><FileThumbnail fileId={hasThumbnail(file) ? file.id : undefined}
                    modified={file.modified} format={file.kind} size={23} /></div>
                  <div style={{ minWidth: 0 }}>
                    <Text className="file-path" size="sm" fw={600}>{file.label || file.path}</Text>
                    {file.label && <Text className="file-path" size="xs" c="dimmed">{file.path}</Text>}
                    <Text size="xs" c={file.missing ? 'red' : 'dimmed'}>
                      {file.missing ? 'Missing from library' : formatFileSize(file.bytes)}
                    </Text>
                  </div>
                </Group>
              </div>
              <Group gap={4}>
                {!file.missing && (
                  <>
                    {(isModel(file) || isImage(file) || isInstructions(file)) && (
                      <Button size="compact-sm" variant="light" onClick={() => setSelected(file)} leftSection={<IconEye size={16} />}>Preview</Button>
                    )}
                    <Button size="compact-sm" variant="subtle" component="a" href={fileURL(file.id, 'download')} leftSection={<IconDownload size={16} />}>Download</Button>
                  </>
                )}
                <Menu position="bottom-end" withinPortal>
                    <Menu.Target>
                      <ActionIcon variant="subtle" aria-label={`File actions for ${file.label || file.path}`}><IconDots size={19} /></ActionIcon>
                    </Menu.Target>
                    <Menu.Dropdown>
                      <Menu.Item leftSection={<IconHistory size={16} />} onClick={() => setVersionFileId(file.id)}>Version history</Menu.Item>
                      {canEdit && <>
                        <Menu.Item leftSection={<IconPencil size={16} />} onClick={() => setEditingFile(file)}>Edit file</Menu.Item>
                        <Menu.Item disabled={!writable} leftSection={<IconUpload size={16} />} onClick={() => setFileAction({ file, action: 'replace' })}>Replace file</Menu.Item>
                        <Menu.Item disabled={!writable} color="red" leftSection={<IconTrash size={16} />} onClick={() => setFileAction({ file, action: 'delete' })}>Delete file</Menu.Item>
                      </>}
                    </Menu.Dropdown>
                  </Menu>
              </Group>
            </Group>
          ))}
        </Stack>
      </Card>
      <PrintHistory projectId={id} files={files} canEdit={canEdit} />
      {canEdit && <FileTrash projectId={id} writable={writable} />}
      <Modal opened={editing} onClose={() => setEditing(false)} title="Edit project" size="lg">
        {editing && <ProjectEditor project={project} coverFiles={files.filter(hasThumbnail)} close={() => setEditing(false)} />}
      </Modal>
      {canEdit && deleting && <DeleteProject project={project} close={() => setDeleting(false)} />}
      {canEdit && addingFiles && <AddProjectFiles project={project} close={() => setAddingFiles(false)} />}
      {canEdit && fileAction && <ChangeProjectFile {...fileAction} projectId={id} close={() => setFileAction(undefined)} />}
      {versionFile && <FileVersions key={versionFile.id} file={versionFile} projectId={id} writable={writable} close={() => setVersionFileId(undefined)} />}
      <Modal opened={!!editingFile} onClose={() => setEditingFile(undefined)} title="Edit file">
        {editingFile && <FileEditor key={editingFile.id} file={editingFile} project={project} close={() => setEditingFile(undefined)} />}
      </Modal>
      <Modal opened={!!selected} onClose={() => setSelected(undefined)} title={selected?.label || selected?.path} size="xl">
        {selected && (
          <Stack gap="sm">
            {isImage(selected)
              ? <img className="embedded-cover" src={fileURL(selected.id, 'image')} alt={selected.label || selected.path} />
              : isInstructions(selected) ? <InlineInstructions file={selected} /> :
                <FilePreview key={selected.id} projectId={String(id)} file={selected} />}
            <Group justify="flex-end">
              {(isImage(selected) || isInstructions(selected)) && <Button variant="default" renderRoot={(props) => <Link {...props} to="/projects/$id/preview/$fileId"
                params={{ id: String(id), fileId: String(selected.id) }} />} leftSection={<IconMaximize size={16} />}>Full page</Button>}
              <Button variant="light" component="a" href={fileURL(selected.id, 'download')} leftSection={<IconDownload size={16} />}>Download original</Button>
            </Group>
          </Stack>
        )}
      </Modal>
    </Stack>
  )
}

function ChangeProjectFile({ file, action, projectId, close }: {
  file: CatalogFile; action: 'replace' | 'delete'; projectId: number; close: () => void
}) {
  const client = useQueryClient()
  const [replacement, setReplacement] = useState<File | null>(null)
  const [note, setNote] = useState('')
  const replacing = action === 'replace'
  const title = replacing ? 'Replace file' : 'Delete file'
  const filename = file.path.split('/').at(-1) || file.path
  const extension = /\.[^.]+$/.exec(filename)?.[0]
  const change = useMutation({
    mutationFn: (selected: File | null) => {
      const endpoint = `/api/files/${file.id}`
      if (!replacing) return api<void>(endpoint, { method: 'DELETE' })
      const body = new FormData()
      if (selected) body.append('file', selected)
      if (file.trackVersions && note.trim()) body.append('note', note)
      return api<void>(`${endpoint}/content`, { method: 'PUT', body })
    },
    onSuccess: async () => {
      client.removeQueries({ queryKey: ['preview', file.id] })
      await Promise.all([
        client.invalidateQueries({ queryKey: ['project', projectId] }),
        client.invalidateQueries({ queryKey: ['projects'] }),
        client.invalidateQueries({ queryKey: ['file-trash', projectId] }),
        client.invalidateQueries({ queryKey: ['file-versions', file.id] }),
        client.invalidateQueries({ queryKey: ['print-history', projectId] }),
      ])
      close()
    },
  })
  return (
    <Modal opened onClose={() => { if (!change.isPending) close() }} title={title}>
      <Stack>
        <Text size="sm" fw={650} className="file-path">{file.path}</Text>
        {replacing ? (
          <><FileInput label="Replacement file" placeholder="Choose a file" accept={extension}
            description="The replacement keeps the original filename and project association."
            value={replacement} onChange={setReplacement} disabled={change.isPending} />
            {file.trackVersions && <Textarea label="Revision note" description="Optional" maxLength={1000} value={note}
              onChange={(event) => setNote(event.currentTarget.value)} disabled={change.isPending} />}
          </>
        ) : <Text size="sm">{file.missing ? 'Remove this missing file from the project?' : 'Move this file to the project’s file trash?'}</Text>}
        {change.isError && <Alert color="red">{change.error.message}</Alert>}
        <Group justify="flex-end">
          <Button variant="default" data-autofocus disabled={change.isPending} onClick={close}>Cancel</Button>
          <Button color={replacing ? undefined : 'red'} disabled={replacing && !replacement} loading={change.isPending}
            onClick={() => change.mutate(replacement)}>{title}</Button>
        </Group>
      </Stack>
    </Modal>
  )
}

function AddProjectFiles({ project, close }: { project: Project; close: () => void }) {
  const client = useQueryClient()
  const [files, setFiles] = useState<File[]>([])
  const [reviewing, setReviewing] = useState(false)
  const endpoint = `/api/libraries/${project.libraryId}/import`
  const review = useMutation({
    mutationFn: () => reviewUpload(endpoint, files),
    onSuccess: () => setReviewing(true),
  })
  const commit = useMutation({
    mutationFn: (token: string) => send<void>(`${endpoint}/${token}`, { projectId: project.id }),
    onSuccess: async () => {
      await Promise.all([
        client.invalidateQueries({ queryKey: ['project', project.id] }),
        client.invalidateQueries({ queryKey: ['projects'] }),
      ])
      close()
    },
  })
  const busy = review.isPending || commit.isPending
  return (
    <Modal opened onClose={() => { if (!busy) close() }} title="Add files" size="lg">
      <Stack>
        <Text size="sm" fw={600} className="file-path">{project.title}</Text>
        {reviewing && review.data ? (
          <ImportFileList files={review.data.files} sizes={review.data.sizes} />
        ) : <UploadDropzone files={files} busy={busy} onChange={(selected) => {
          setFiles(selected)
          review.reset()
          commit.reset()
        }} />}
        {(review.error || commit.error) && <Alert color="red">{(review.error || commit.error)?.message}</Alert>}
        <Group justify="space-between">
          <Button variant="default" disabled={busy} onClick={() => {
            if (!reviewing) close()
            else { setReviewing(false); commit.reset() }
          }}>{reviewing ? 'Back' : 'Cancel'}</Button>
          {reviewing ? (
            <Button loading={commit.isPending} leftSection={<IconUpload size={16} />}
              onClick={() => { if (review.data) commit.mutate(review.data.token) }}>Add files</Button>
          ) : (
            <Button disabled={!files.length} loading={review.isPending} onClick={() => {
              if (review.data) setReviewing(true)
              else review.mutate()
            }}>Review files</Button>
          )}
        </Group>
      </Stack>
    </Modal>
  )
}

function DeleteProject({ project, close }: { project: Project; close: () => void }) {
  const client = useQueryClient()
  const navigate = useNavigate()
  const [confirmation, setConfirmation] = useState('')
  const remove = useMutation({
    mutationFn: () => send<void>(`/api/projects/${project.id}`, { confirmation }, 'DELETE'),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: ['projects'] })
      await navigate({ to: '/', replace: true })
      client.removeQueries({ queryKey: ['project', project.id], exact: true })
    },
  })
  return (
    <Modal opened onClose={() => { if (!remove.isPending) close() }} title="Delete project">
      <Stack>
        <Alert color="red">This permanently deletes the project, its metadata and print history, and all files assigned to it, including files in trash and in other folders. You can only recover them from a backup.</Alert>
        <TextInput label={<>Type <strong>{project.title}</strong> to confirm</>} value={confirmation}
          disabled={remove.isPending} autoComplete="off" onChange={(event) => setConfirmation(event.currentTarget.value)} />
        {remove.isError && <Alert color="red">{remove.error.message}</Alert>}
        <Group justify="flex-end">
          <Button variant="default" data-autofocus disabled={remove.isPending} onClick={close}>Cancel</Button>
          <Button color="red" disabled={confirmation !== project.title} loading={remove.isPending} onClick={() => remove.mutate()}>Delete permanently</Button>
        </Group>
      </Stack>
    </Modal>
  )
}

function ProjectEditor({ project, coverFiles, close }: { project: Project; coverFiles: CatalogFile[]; close: () => void }) {
  const client = useQueryClient()
  const [fields, setFields] = useState<ProjectFields>(() => ({
    title: project.title,
    creator: project.creator,
    sourceUrl: project.sourceUrl,
    notes: project.notes,
    tags: project.tags,
    collections: project.collections,
    printStatus: project.printStatus,
    printNotes: project.printNotes,
  }))
  const [preview, setPreview] = useState(
    project.coverIcon ? `icon:${project.coverIcon}` :
      coverFiles.some((file) => file.id === project.coverFileId) ? `file:${project.coverFileId}` : 'auto',
  )
  const update = useMutation({
    mutationFn: () => send<ProjectDetail>(`/api/projects/${project.id}`, {
      ...fields,
      coverFileId: preview.startsWith('file:') ? Number(preview.slice(5)) : undefined,
      coverIcon: preview.startsWith('icon:') ? preview.slice(5) : undefined,
    }, 'PUT'),
    onSuccess: (data) => {
      client.setQueryData(['project', project.id], data)
      void client.invalidateQueries({ queryKey: ['projects'] })
      close()
    },
  })
  return (
    <form onSubmit={(event) => { event.preventDefault(); update.mutate() }}>
      <Stack>
        <ProjectMetadata fields={fields} onChange={setFields} />
        <PreviewPicker value={preview} onChange={setPreview}
          images={coverFiles.map((file) => ({ value: `file:${file.id}`, label: file.label || file.path }))} />
        {update.isError && <Alert color="red">{update.error.message}</Alert>}
        <Group justify="flex-end"><Button type="submit" loading={update.isPending}>Save project</Button></Group>
      </Stack>
    </form>
  )
}

function FileEditor({ file, project, close }: { file: CatalogFile; project: Project; close: () => void }) {
  const client = useQueryClient()
  const [label, setLabel] = useState(file.label)
  const [target, setTarget] = useState(String(project.id))
  const [newTitle, setNewTitle] = useState('')
  const [search, setSearch] = useState('')
  const projects = useQuery({
    queryKey: ['projects', 'move', project.libraryId, search],
    queryFn: ({ signal }) => api<{ projects: Project[] }>(`/api/projects?library=${project.libraryId}&q=${encodeURIComponent(search)}`, { signal }),
  })
  const destinations = [
    { value: String(project.id), label: project.title },
    { value: 'new', label: 'Create a project…' },
    ...(projects.data?.projects || []).filter((item) => item.id !== project.id).map((item) => ({ value: String(item.id), label: item.title })),
  ]
  const update = useMutation({
    mutationFn: () => send(`/api/files/${file.id}`, {
      label, projectId: target === 'new' ? undefined : Number(target), newProjectTitle: target === 'new' ? newTitle : undefined,
    }, 'PUT'),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ['project'] })
      void client.invalidateQueries({ queryKey: ['projects'] })
      close()
    },
  })
  return (
    <form onSubmit={(event) => { event.preventDefault(); update.mutate() }}>
      <Stack>
        <Text size="sm" c="dimmed" className="file-path">{file.path}</Text>
        <TextInput label="File label" value={label} onChange={(event) => setLabel(event.currentTarget.value)} />
        <Select label="Project" searchable data={destinations} value={target} onSearchChange={setSearch} onChange={(value) => setTarget(value || String(project.id))} />
        {target === 'new' && <TextInput label="New project title" value={newTitle} onChange={(event) => setNewTitle(event.currentTarget.value)} required />}
        {update.isError && <Alert color="red">{update.error.message}</Alert>}
        <Group justify="flex-end"><Button type="submit" loading={update.isPending}>Save file</Button></Group>
      </Stack>
    </form>
  )
}
