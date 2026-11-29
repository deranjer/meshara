import { Alert, Button, Card, Group, Loader, Modal, Stack, Text, Title } from '@mantine/core'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api, send } from './api'

type ConsentInfo = { clientName: string; redirectHost: string; canWrite: boolean }
type Connection = { id: number; name: string; write: boolean; created: string }
const endpoint = '/api/mcp/connections'

export function MCPConsent() {
  const query = window.location.search.slice(1)
  const info = useQuery({
    queryKey: ['mcp-consent', query],
    queryFn: ({ signal }) => api<ConsentInfo>(`/api/mcp/consent?${query}`, { signal }),
    retry: false,
  })
  const decision = useMutation({
    mutationFn: (choice: { approve: boolean; write: boolean }) =>
      send<{ redirectUrl: string }>('/api/mcp/consent', { query, ...choice }),
    onSuccess: ({ redirectUrl }) => window.location.assign(redirectUrl),
  })
  return (
    <Card withBorder maw={640} mx="auto" padding="lg">
      <Stack>
        <Title order={1}>Connect an AI client</Title>
        {info.isPending && <Loader size="sm" aria-label="Checking connection request" />}
        {info.error && <Alert color="red">{info.error.message}</Alert>}
        {decision.error && <Alert color="red">{decision.error.message}</Alert>}
        {info.data && <>
          <Text><strong>{info.data.clientName}</strong> is requesting access to Meshara. You’ll return to <strong>{info.data.redirectHost}</strong>.</Text>
          {info.data.canWrite && <Text size="sm" c="dimmed">Read and write access includes file changes, deletions of individual files, and account management. Project and library deletion require the Meshara web interface.</Text>}
          <Group>
            <Button variant="default" disabled={decision.isPending} onClick={() => decision.mutate({ approve: false, write: false })}>Decline</Button>
            <Button variant="light" disabled={decision.isPending} onClick={() => decision.mutate({ approve: true, write: false })}>Allow read-only</Button>
            {info.data.canWrite && <Button disabled={decision.isPending} onClick={() => decision.mutate({ approve: true, write: true })}>Allow read and write</Button>}
          </Group>
        </>}
      </Stack>
    </Card>
  )
}

export function MCPConnections() {
  const client = useQueryClient()
  const [chosen, setChosen] = useState<Connection>()
  const connections = useQuery({
    queryKey: ['mcp-connections'],
    queryFn: async ({ signal }) => {
      const response = await fetch(endpoint, { signal })
      if (response.status === 404) return null
      if (!response.ok) throw new Error('Could not load connected apps.')
      return response.json() as Promise<Connection[]>
    },
    retry: false,
  })
  const revoke = useMutation({
    mutationFn: (id: number) => api<void>(`${endpoint}/${id}`, { method: 'DELETE' }),
    onSuccess: async () => {
      setChosen(undefined)
      await client.invalidateQueries({ queryKey: ['mcp-connections'] })
    },
  })
  if (connections.data === null) return null
  return (
    <Card withBorder maw={780} mx="auto" w="100%">
      <Stack>
        <Title order={2} size="h3">Connected apps</Title>
        {connections.isPending && <Loader size="sm" aria-label="Loading connected apps" />}
        {connections.error && <Alert color="red">{connections.error.message}</Alert>}
        {connections.data?.length === 0 && <Text c="dimmed" size="sm">No AI clients connected.</Text>}
        {connections.data?.map((entry) => (
          <Group key={entry.id} justify="space-between" className="file-row">
            <div>
              <Text fw={600}>{entry.name}</Text>
              <Text size="sm" c="dimmed">{entry.write ? 'Read and write' : 'Read-only'} · {new Date(entry.created).toLocaleString()}</Text>
            </div>
            <Button variant="subtle" color="red" onClick={() => { revoke.reset(); setChosen(entry) }}>Disconnect</Button>
          </Group>
        ))}
      </Stack>
      {chosen && <Modal opened title={`Disconnect ${chosen.name}?`} onClose={() => { if (!revoke.isPending) setChosen(undefined) }}>
        <Stack>
          <Text size="sm">The client will need approval before it can access Meshara again.</Text>
          {revoke.error && <Alert color="red">{revoke.error.message}</Alert>}
          <Group justify="flex-end">
            <Button variant="default" disabled={revoke.isPending} onClick={() => setChosen(undefined)}>Cancel</Button>
            <Button color="red" loading={revoke.isPending} onClick={() => revoke.mutate(chosen.id)}>Disconnect</Button>
          </Group>
        </Stack>
      </Modal>}
    </Card>
  )
}
