import { Alert, Button, Card, Group, Loader, Select, Stack, Stepper, Text, TextInput, Title, UnstyledButton } from '@mantine/core'
import { IconUpload } from '@tabler/icons-react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate } from '@tanstack/react-router'
import { useRef, useState } from 'react'
import { useAccount } from './Account'
import { api, send, type Library, type ProjectFields } from './api'
import { formatFileSize } from './file-size'
import { PreviewPicker, ProjectMetadata } from './ProjectFields'

const emptyProject: ProjectFields = { title: '', creator: '', sourceUrl: '', tags: [], collections: [], notes: '', printStatus: '', printNotes: '' }
const imagePattern = /\.(png|jpe?g|gif|webp)$/i

function projectFolderSlug(title: string) {
  const slug = title.toLowerCase().normalize('NFKD').replace(/(\p{Script=Latin})\p{M}+/gu, '$1').normalize('NFC')
    .replace(/[^\p{L}\p{N}\p{M}]+/gu, '-').replace(/^-+|-+$/g, '')
  const encoder = new TextEncoder()
  let folder = ''
  let remainingBytes = 160
  for (const char of slug) {
    remainingBytes -= encoder.encode(char).length
    if (remainingBytes < 0) break
    folder += char
  }
  folder = folder.replace(/-+$/, '')
  if (/^(con|prn|aux|nul|com[1-9]|lpt[1-9])$/.test(folder)) return `${folder}-project`
  return folder || 'project'
}

export function ImportPage({ libraryId }: { libraryId?: string }) {
  const admin = useAccount().role === 'admin'
  return admin ? <ImportWizard key={libraryId ?? 'all'} libraryId={libraryId} /> : <Alert>Administrator access is required to import projects.</Alert>
}

function ImportWizard({ libraryId }: { libraryId?: string }) {
  const client = useQueryClient()
  const navigate = useNavigate()
  const [library, setLibrary] = useState<string | null>(libraryId ?? null)
  const [step, setStep] = useState(libraryId ? 1 : 0)
  const [files, setFiles] = useState<File[]>([])
  const [folderOverride, setFolderOverride] = useState<string>()
  const [fields, setFields] = useState(emptyProject)
  const folder = folderOverride ?? projectFolderSlug(fields.title)
  const [preview, setPreview] = useState('auto')
  const libraries = useQuery({
    queryKey: ['libraries'],
    queryFn: ({ signal }) => api<{ libraries: Library[] }>('/api/libraries', { signal }),
  })
  const writable = libraries.data?.libraries.filter((item) => !item.readOnly) ?? []
  const target = writable.find((item) => String(item.id) === library)
  const endpoint = `/api/libraries/${library}/import`
  const review = useMutation({
    mutationFn: () => reviewUpload(endpoint, files),
    onSuccess: (result) => {
      const name = files[0]?.name.replace(/\.[^.]+$/, '').slice(0, 160) ?? ''
      setFields((current) => ({ ...current, title: current.title || name }))
      if (preview.startsWith('file:') && !result.files.includes(preview.slice(5))) setPreview('auto')
      setStep(2)
    },
  })
  const commit = useMutation({
    mutationFn: () => send<{ projectId: number }>(`${endpoint}/${review.data?.token}`, {
      destination: folder,
      project: { ...fields, coverIcon: preview.startsWith('icon:') ? preview.slice(5) : undefined },
      coverPath: preview.startsWith('file:') ? preview.slice(5) : undefined,
    }),
    onSuccess: async ({ projectId }) => {
      await client.invalidateQueries({ queryKey: ['projects'] })
      await navigate({ to: '/projects/$id', params: { id: String(projectId) } })
    },
  })
  const firstStep = libraryId ? 1 : 0
  const busy = review.isPending || commit.isPending
  const images = review.data?.files.filter((name) => imagePattern.test(name)) ?? []
  const ready = !!target && (step !== 1 || files.length > 0) && (step !== 2 || !!(fields.title.trim() && folder.trim()))
  const back = () => { commit.reset(); setStep((current) => current - 1) }
  if (libraries.isPending) return <Loader aria-label="Loading libraries" />
  if (libraries.isError) return <Alert color="red">{libraries.error.message}</Alert>
  if (!writable.length || (libraryId && !target)) return (
    <Stack align="flex-start">
      <Title order={1}>Import project</Title>
      <Alert>{libraryId ? 'This library is unavailable for uploads.' : 'Enable uploads on a library before importing a project.'}</Alert>
      <Button component={Link} to="/libraries">Manage libraries</Button>
    </Stack>
  )
  return (
    <Stack gap="lg" maw={900} mx="auto" className="import-wizard">
      <div className="page-heading">
        <Title order={1}>Import project</Title>
        {target && <Text c="dimmed" mt={4}>{target.name}</Text>}
      </div>
      <Stepper active={step - firstStep} allowNextStepsSelect={false} size="sm" className="import-steps">
        {!libraryId && <Stepper.Step label="Library" />}
        <Stepper.Step label="Files" />
        <Stepper.Step label="Details" />
        <Stepper.Step label="Review" />
      </Stepper>
      <Card withBorder padding="xl">
        <form onSubmit={(event) => {
          event.preventDefault()
          if (busy || (step > 0 && !target)) return
          if (step === 0 && target) setStep(1)
          if (step === 1 && files.length) {
            if (review.data) setStep(2)
            else review.mutate()
          }
          if (step === 2 && fields.title.trim() && folder.trim()) setStep(3)
          if (step === 3 && review.data) commit.mutate()
        }}>
          <Stack gap="lg">
            {step === 0 && <Select label="Import into" placeholder="Choose a library" value={library} data={writable.map((item) => ({ value: String(item.id), label: item.name }))}
              onChange={(value) => { setLibrary(value); review.reset() }} required />}
            {step === 1 && <UploadDropzone files={files} busy={busy} onChange={(items) => { setFiles(items); review.reset(); commit.reset() }} />}
            {step === 2 && (
              <>
                <ProjectMetadata fields={fields} onChange={setFields} />
                <PreviewPicker images={images.map((name) => ({ value: `file:${name}`, label: name }))} value={preview} onChange={setPreview} />
                <div>
                  <TextInput label="Folder name" description="The folder Meshara will create inside the selected library."
                    value={folder} onChange={(event) => setFolderOverride(event.currentTarget.value)} required maxLength={160} />
                  {folderOverride !== undefined && (
                    <Button variant="subtle" size="compact-xs" mt={4} onClick={() => setFolderOverride(undefined)}>Use title-derived name</Button>
                  )}
                </div>
              </>
            )}
            {step === 3 && (
              <Stack gap="sm">
                <Title order={2} size="h3">{fields.title}</Title>
                <Text size="sm" className="file-path">{target?.name} / {folder}</Text>
                {fields.tags.length > 0 && <Text size="sm">Tags · {fields.tags.join(', ')}</Text>}
                <Text size="sm" fw={600}>{review.data?.files.length} {(review.data?.files.length ?? 0) === 1 ? 'file' : 'files'}</Text>
                {review.data && <ImportFileList files={review.data.files} sizes={review.data.sizes} />}
              </Stack>
            )}
            {(review.error || commit.error) && <Alert color="red">{(review.error || commit.error)?.message}</Alert>}
            <Group justify="space-between">
              {step > firstStep ? <Button variant="default" disabled={busy} onClick={back}>Back</Button> :
                <Button variant="default" component={Link} to={libraryId ? '/libraries' : '/'}>Cancel</Button>}
              <Button type="submit" disabled={!ready}
                loading={busy} leftSection={step === 3 ? <IconUpload size={18} /> : undefined}>
                {step === 3 ? 'Import project' : 'Continue'}
              </Button>
            </Group>
          </Stack>
        </form>
      </Card>
    </Stack>
  )
}

export function reviewUpload(endpoint: string, files: File[]) {
  const body = new FormData()
  for (const file of files) body.append('files', file, file.webkitRelativePath || file.name)
  return api<{ token: string; files: string[]; sizes?: Record<string, number> }>(`${endpoint}/review`, { method: 'POST', body })
}

export function ImportFileList({ files, sizes }: { files: string[]; sizes?: Record<string, number> }) {
  return <ul className="import-list">{files.map((name) => <li key={name} className="file-path">
    {name}{typeof sizes?.[name] === 'number' && <Text span size="xs" c="dimmed"> · {formatFileSize(sizes[name])}</Text>}
  </li>)}</ul>
}

export function UploadDropzone({ files, busy, onChange }: { files: File[]; busy: boolean; onChange: (files: File[]) => void }) {
  const [dragging, setDragging] = useState(false)
  const picker = useRef<HTMLInputElement>(null)
  const fileKey = (file: File) => JSON.stringify([file.webkitRelativePath || file.name, file.size, file.lastModified])
  const addFiles = (incoming: File[]) => {
    if (busy || !incoming.length) return
    onChange([...new Map([...files, ...incoming].map((file) => [fileKey(file), file])).values()])
  }
  return (
    <Stack gap="sm">
      <div className="upload-dropzone" data-dragging={dragging && !busy ? true : undefined}
        onDragOver={(event) => {
          if (!event.dataTransfer.types.includes('Files')) return
          event.preventDefault()
          event.dataTransfer.dropEffect = busy ? 'none' : 'copy'
          if (!busy) setDragging(true)
        }}
        onDragLeave={(event) => {
          if (event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget)) return
          setDragging(false)
        }}
        onDrop={(event) => {
          event.preventDefault()
          setDragging(false)
          addFiles(Array.from(event.dataTransfer.files))
        }}>
        <input ref={picker} hidden type="file" multiple disabled={busy}
          onChange={(event) => {
            addFiles(Array.from(event.currentTarget.files ?? []))
            event.currentTarget.value = ''
          }} />
        <UnstyledButton type="button" className="upload-dropzone-button" disabled={busy}
          onClick={() => picker.current?.click()}>
          <IconUpload size={25} stroke={1.6} aria-hidden />
          <Text component="span" fw={650} size="sm">{dragging && !busy ? 'Drop to add files' : 'Drop files here or click to browse'}</Text>
          <Text component="span" c="dimmed" size="xs">Individual files or ZIP archives</Text>
        </UnstyledButton>
      </div>
      {files.length > 0 && (
        <Stack gap={4}>
          <Group justify="space-between">
            <Text role="status" size="sm" fw={600}>{files.length === 1 ? '1 file selected' : `${files.length} files selected`}</Text>
            <Button variant="subtle" size="compact-sm" disabled={busy}
              onClick={() => onChange([])}>Clear selection</Button>
          </Group>
          <ul className="import-list">
            {files.map((file) => <li key={fileKey(file)} className="file-path">
              {file.webkitRelativePath || file.name}<Text span size="xs" c="dimmed"> · {formatFileSize(file.size)}</Text>
            </li>)}
          </ul>
        </Stack>
      )}
    </Stack>
  )
}
