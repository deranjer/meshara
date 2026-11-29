import { Accordion, ColorSwatch, Group, SimpleGrid, Stack, Table, Text } from '@mantine/core'
import { IconPrinter } from '@tabler/icons-react'
import type { PrintSettings } from './api'

const pretty = (value?: string) => value?.replaceAll('_', ' ')
const quantity = (value: number | undefined, unit: string) => value === undefined ? undefined : `${value}${unit}`

export function PrintSettingsPanel({ settings }: { settings: PrintSettings }) {
  const rows = [
    ['Printer', settings.printer],
    ['Process', settings.process],
    ['Nozzle diameter', settings.nozzleDiameters?.map((diameter) => `${diameter} mm`).join(', ')],
    ['Layer height', quantity(settings.layerHeight, ' mm')],
    ['First layer height', quantity(settings.firstLayerHeight, ' mm')],
    ['Infill', [quantity(settings.infill, '%'), pretty(settings.infillPattern)].filter(Boolean).join(' · ')],
    ['Supports', settings.supports === undefined ? undefined : settings.supports ? pretty(settings.supportType) || 'Enabled' : 'Off'],
    ['Build surface', pretty(settings.bedType)],
  ].filter(([, value]) => !!value)
  const filaments = settings.filaments ?? []
  const nozzle = filaments.some((item) => item.firstNozzle !== undefined || item.nozzle !== undefined)
  const bed = filaments.some((item) => item.firstBed !== undefined || item.bed !== undefined)
  return (
    <Accordion variant="contained">
      <Accordion.Item value="print-settings">
        <Accordion.Control icon={<IconPrinter size={20} />}>Print settings</Accordion.Control>
        <Accordion.Panel>
          <Stack gap="md">
            <Text size="xs" c="dimmed">Saved project settings. Individual objects can have overrides.</Text>
            {rows.length > 0 && (
              <SimpleGrid component="dl" cols={{ base: 1, xs: 2, sm: 3 }} spacing="sm" m={0}>
                {rows.map(([label, value]) => (
                  <div key={label}>
                    <Text component="dt" size="xs" c="dimmed">{label}</Text>
                    <Text component="dd" size="sm" fw={550} m={0} className="file-path">{value}</Text>
                  </div>
                ))}
              </SimpleGrid>
            )}
            {filaments.length > 0 && (
              <Table.ScrollContainer minWidth={nozzle || bed ? 430 : 220}>
                <Table verticalSpacing="xs">
                  <Table.Thead>
                    <Table.Tr>
                      <Table.Th>Filament slot</Table.Th>
                      {nozzle && <Table.Th>Nozzle (first / rest)</Table.Th>}
                      {bed && <Table.Th>Bed (first / rest)</Table.Th>}
                    </Table.Tr>
                  </Table.Thead>
                  <Table.Tbody>
                    {filaments.map((item) => (
                      <Table.Tr key={item.slot}>
                        <Table.Td>
                          <Group gap={6} wrap="nowrap">
                            {item.color && <ColorSwatch color={item.color} size={14} aria-hidden />}
                            <Text size="sm" className="file-path">{item.slot}{(item.profile || item.material) && ` · ${item.profile || item.material}`}</Text>
                          </Group>
                        </Table.Td>
                        {nozzle && <Table.Td>{temperaturePair(item.firstNozzle, item.nozzle)}</Table.Td>}
                        {bed && <Table.Td>{temperaturePair(item.firstBed, item.bed)}</Table.Td>}
                      </Table.Tr>
                    ))}
                  </Table.Tbody>
                </Table>
              </Table.ScrollContainer>
            )}
          </Stack>
        </Accordion.Panel>
      </Accordion.Item>
    </Accordion>
  )
}

function temperaturePair(first?: number, rest?: number) {
  return `${quantity(first, ' °C') ?? '—'} / ${quantity(rest, ' °C') ?? '—'}`
}
