import { Alert, Avatar, Badge, Button, Card, Group, Loader, Modal, PasswordInput, Select, Stack, Table, Text, TextInput, Title, VisuallyHidden } from '@mantine/core'
import { IconUserPlus } from '@tabler/icons-react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useAccount, type User } from './Account'
import { api, send } from './api'

const usersKey = ['users']

export function Users() {
  const account = useAccount()
  return account.role === 'admin' ? <UserManagement account={account} /> : (
    <Alert title="Administrator access required">Only administrators can manage users.</Alert>
  )
}

function UserManagement({ account }: { account: User }) {
  const client = useQueryClient()
  const [creating, setCreating] = useState(false)
  const [selected, setSelected] = useState<User | null>(null)
  const users = useQuery({
    queryKey: usersKey,
    queryFn: ({ signal }) => api<{ users: User[] }>('/api/users', { signal }),
  })
  const update = useMutation({
    mutationFn: (user: User) => send<User>(`/api/users/${user.id}`, { disabled: !user.disabled }, 'PATCH'),
    onSuccess: () => {
      setSelected(null)
      void client.invalidateQueries({ queryKey: usersKey })
    },
  })
  const closeUpdate = () => {
    if (!update.isPending) { setSelected(null); update.reset() }
  }
  return (
    <Stack gap="lg">
      <Group className="page-heading" justify="space-between">
        <Title order={1}>Users</Title>
        <Button leftSection={<IconUserPlus size={18} />} onClick={() => setCreating(true)}>Add user</Button>
      </Group>
      {users.isPending && <Loader size="sm" aria-label="Loading users" />}
      {users.isError && <Alert color="red">{users.error.message}</Alert>}
      {users.data && (
        <Card withBorder padding={0}>
          <Table.ScrollContainer minWidth={480}>
            <Table verticalSpacing="sm" horizontalSpacing="md">
              <Table.Thead><Table.Tr>
                <Table.Th>Username</Table.Th><Table.Th>Role</Table.Th><Table.Th>Status</Table.Th>
                <Table.Th><VisuallyHidden>Actions</VisuallyHidden></Table.Th>
              </Table.Tr></Table.Thead>
              <Table.Tbody>
                {users.data.users.map((user) => (
                  <Table.Tr key={user.id}>
                    <Table.Td>
                      <Group gap="sm" wrap="nowrap">
                        <Avatar size="sm" color="teal" name={user.username} aria-hidden />
                        <Text size="sm" fw={600}>{user.username} {user.id === account.id && <Text span c="dimmed" size="xs">(you)</Text>}</Text>
                      </Group>
                    </Table.Td>
                    <Table.Td>{user.role === 'admin' ? 'Administrator' : 'Viewer'}</Table.Td>
                    <Table.Td><Badge variant="light" color={user.disabled ? 'gray' : 'teal'}>{user.disabled ? 'Disabled' : 'Active'}</Badge></Table.Td>
                    <Table.Td ta="right">
                      {user.id !== account.id && (
                        <Button variant="subtle" size="compact-sm" color={user.disabled ? 'teal' : 'red'} onClick={() => setSelected(user)}>
                          {user.disabled ? 'Enable' : 'Disable'}
                        </Button>
                      )}
                    </Table.Td>
                  </Table.Tr>
                ))}
              </Table.Tbody>
            </Table>
          </Table.ScrollContainer>
        </Card>
      )}
      {creating && <CreateUser onClose={() => setCreating(false)} />}
      <Modal opened={!!selected} onClose={closeUpdate} title={selected?.disabled ? 'Enable user' : 'Disable user'}>
        {selected && (
          <Stack>
            <Text size="sm">{selected.disabled ? `${selected.username} will be able to sign in again.` : `${selected.username} will be signed out on all devices.`}</Text>
            {update.isError && <Alert color="red">{update.error.message}</Alert>}
            <Group justify="flex-end">
              <Button variant="default" disabled={update.isPending} onClick={closeUpdate}>Cancel</Button>
              <Button color={selected.disabled ? 'teal' : 'red'} loading={update.isPending} onClick={() => update.mutate(selected)}>
                {selected.disabled ? 'Enable account' : 'Disable account'}
              </Button>
            </Group>
          </Stack>
        )}
      </Modal>
    </Stack>
  )
}

function CreateUser({ onClose }: { onClose: () => void }) {
  const client = useQueryClient()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [role, setRole] = useState('viewer')
  const create = useMutation({
    mutationFn: () => send<User>('/api/users', { username, password, role }),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: usersKey })
      onClose()
    },
  })
  const close = () => { if (!create.isPending) onClose() }
  return (
    <Modal opened onClose={close} title="Add user">
      <form onSubmit={(event) => { event.preventDefault(); create.mutate() }}>
        <Stack>
          <TextInput label="Username" data-autofocus autoCapitalize="none" autoComplete="off" minLength={3} maxLength={40}
            value={username} onChange={(event) => setUsername(event.currentTarget.value)} required />
          <PasswordInput label="Password" autoComplete="new-password" minLength={12} maxLength={72}
            description="Use at least 12 characters." value={password} onChange={(event) => setPassword(event.currentTarget.value)} required />
          <Select label="Role" value={role} allowDeselect={false} onChange={(value) => { if (value) setRole(value) }}
            data={[{ value: 'viewer', label: 'Viewer' }, { value: 'admin', label: 'Administrator' }]}
            description={role === 'admin' ? 'Manage users, libraries, and catalog content.' : 'Browse, preview, and download catalog files.'} />
          {create.isError && <Alert color="red">{create.error.message}</Alert>}
          <Group justify="flex-end">
            <Button variant="default" disabled={create.isPending} onClick={close}>Cancel</Button>
            <Button type="submit" loading={create.isPending}>Add user</Button>
          </Group>
        </Stack>
      </form>
    </Modal>
  )
}
