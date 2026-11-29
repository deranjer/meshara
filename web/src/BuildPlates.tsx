import { Button, Card, Group, Modal, NumberInput, Stack, Text, TextInput, Title } from '@mantine/core'
import { randomId, useLocalStorage } from '@mantine/hooks'
import { IconPlus } from '@tabler/icons-react'
import { useState } from 'react'

export type BuildPlate = { id: string; name: string; width: number; depth: number }
const defaultPlates: BuildPlate[] = [{ id: 'default', name: '256 mm square', width: 256, depth: 256 }]

export function useBuildPlates() {
  return useLocalStorage<BuildPlate[]>({ key: 'meshara-build-plates', defaultValue: defaultPlates })
}

export function BuildPlateSettings() {
  const [plates, setPlates] = useBuildPlates()
  const [editing, setEditing] = useState<BuildPlate | 'new' | null>(null)
  return (
    <Stack maw={780} mx="auto">
      <Title order={1}>Settings</Title>
      <Card withBorder padding="lg">
        <Stack>
          <Group justify="space-between">
            <Title order={2} size="h3">Build plates</Title>
            <Button leftSection={<IconPlus size={17} />} onClick={() => setEditing('new')}>Add build plate</Button>
          </Group>
          <Text size="sm" c="dimmed">Presets are saved in this browser and available in the model viewer.</Text>
          {plates.map((plate) => (
            <Group key={plate.id} justify="space-between" className="file-row">
              <div>
                <Text fw={600} className="file-path">{plate.name}</Text>
                <Text size="sm" c="dimmed">{plate.width} × {plate.depth} mm</Text>
              </div>
              <Button variant="default" size="compact-sm" aria-label={`Edit ${plate.name}`} onClick={() => setEditing(plate)}>Edit</Button>
            </Group>
          ))}
        </Stack>
      </Card>
      <Modal opened={editing !== null} onClose={() => setEditing(null)} title={editing === 'new' ? 'Add build plate' : 'Edit build plate'}>
        {editing && <PlateForm key={editing === 'new' ? 'new' : editing.id} plate={editing === 'new' ? undefined : editing}
          onSave={(plate) => {
            setPlates((current) => editing === 'new' ? [...current, plate] : current.map((item) => item.id === plate.id ? plate : item))
            setEditing(null)
          }}
          onRemove={editing === 'new' ? undefined : () => {
            setPlates((current) => current.filter((plate) => plate.id !== editing.id))
            setEditing(null)
          }} />}
      </Modal>
    </Stack>
  )
}

function PlateForm({ plate, onSave, onRemove }: {
  plate?: BuildPlate
  onSave: (plate: BuildPlate) => void
  onRemove?: () => void
}) {
  const [name, setName] = useState(plate?.name ?? '')
  const [width, setWidth] = useState<number | string>(plate?.width ?? 256)
  const [depth, setDepth] = useState<number | string>(plate?.depth ?? 256)
  const validSize = (size: number | string): size is number => typeof size === 'number' && size >= 1 && size <= 10000
  return (
    <form onSubmit={(event) => {
      event.preventDefault()
      if (name.trim() && validSize(width) && validSize(depth)) {
        onSave({ id: plate?.id ?? randomId(), name: name.trim(), width, depth })
      }
    }}>
      <Stack>
        <TextInput label="Name" value={name} maxLength={80} required onChange={(event) => setName(event.currentTarget.value)} />
        <Group grow>
          <NumberInput label="Width (X)" suffix=" mm" min={1} max={10000} value={width} onChange={setWidth} required />
          <NumberInput label="Depth (Y)" suffix=" mm" min={1} max={10000} value={depth} onChange={setDepth} required />
        </Group>
        <Group justify="space-between">
          {onRemove && <Button variant="subtle" color="red" onClick={onRemove}>Delete preset</Button>}
          <Button ml="auto" type="submit" disabled={!name.trim() || !validSize(width) || !validSize(depth)}>Save build plate</Button>
        </Group>
      </Stack>
    </form>
  )
}
