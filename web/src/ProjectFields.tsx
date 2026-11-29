import { Select, SimpleGrid, Stack, TagsInput, TextInput, Textarea } from '@mantine/core'
import { IconBox, IconCube, IconLayersIntersect, IconPrinter, IconRuler2, IconShape, IconTopologyStar3, IconVector } from '@tabler/icons-react'
import type { ProjectFields as Fields } from './api'

export const printStatusOptions = [
  { value: 'planned', label: 'Planned' },
  { value: 'printing', label: 'Printing' },
  { value: 'printed', label: 'Printed' },
  { value: 'needs-reprint', label: 'Needs reprint' },
]

const formatIcons = {
  '3mf': { label: '3MF', icon: IconLayersIntersect },
  stl: { label: 'STL', icon: IconCube },
  obj: { label: 'OBJ', icon: IconShape },
  step: { label: 'STEP', icon: IconRuler2 },
  iges: { label: 'IGES', icon: IconVector },
  cad: { label: 'CAD', icon: IconBox },
  mesh: { label: 'Mesh', icon: IconTopologyStar3 },
  gcode: { label: 'G-code', icon: IconPrinter },
}

export function PreviewIcon({ format, size = 52 }: { format?: string; size?: number }) {
  const key = format === 'stp' ? 'step' : format === 'igs' ? 'iges' : format
  const item = Object.hasOwn(formatIcons, key ?? '') ? formatIcons[key as keyof typeof formatIcons] : undefined
  const Icon = item?.icon ?? (format ? IconTopologyStar3 : IconBox)
  return <Icon size={size} stroke={1.4} aria-hidden />
}

const iconOptions = Object.entries(formatIcons).map(([format, { label }]) => ({
  value: `icon:${format}`, label: `${label} icon`,
}))

export function PreviewPicker({ images, value, onChange }: {
  images: { value: string; label: string }[]
  value: string
  onChange: (value: string) => void
}) {
  return (
    <Select label="Catalog preview" value={value} allowDeselect={false} onChange={(choice) => { if (choice) onChange(choice) }}
      data={[
        { value: 'auto', label: 'Automatic image or format icon' },
        ...(images.length ? [{ group: 'Project files', items: images }] : []),
        { group: 'Format icons', items: iconOptions },
      ]}
      renderOption={({ option }) => option.value.startsWith('icon:') ? (
        <span className="preview-icon-option"><PreviewIcon format={option.value.slice(5)} size={19} />{option.label}</span>
      ) : option.label} />
  )
}

export function ProjectMetadata({ fields, onChange }: { fields: Fields; onChange: (fields: Fields) => void }) {
  return (
    <Stack gap="md">
      <TextInput label="Project title" value={fields.title} required maxLength={240}
        onChange={(event) => onChange({ ...fields, title: event.currentTarget.value })} />
      <SimpleGrid cols={{ base: 1, sm: 2 }}>
        <TextInput label="Creator" value={fields.creator} maxLength={240}
          onChange={(event) => onChange({ ...fields, creator: event.currentTarget.value })} />
        <TextInput label="Source URL" type="url" value={fields.sourceUrl} maxLength={2048}
          onChange={(event) => onChange({ ...fields, sourceUrl: event.currentTarget.value })} />
        <TagsInput label="Tags" value={fields.tags} onChange={(tags) => onChange({ ...fields, tags })} maxTags={100} />
        <TagsInput label="Collections" value={fields.collections} onChange={(collections) => onChange({ ...fields, collections })} maxTags={100} />
      </SimpleGrid>
      <Textarea label="Notes" value={fields.notes} onChange={(event) => onChange({ ...fields, notes: event.currentTarget.value })}
        autosize minRows={3} maxLength={20000} />
      <Select label="Print status" clearable value={fields.printStatus || null}
        onChange={(value) => onChange({ ...fields, printStatus: value || '' })} data={printStatusOptions} />
      <Textarea label="Print notes" value={fields.printNotes} onChange={(event) => onChange({ ...fields, printNotes: event.currentTarget.value })}
        autosize minRows={2} maxLength={20000} />
    </Stack>
  )
}
