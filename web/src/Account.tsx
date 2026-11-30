import { Alert, Button, Card, Center, Loader, PasswordInput, Stack, Text, TextInput, Title } from '@mantine/core'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createContext, useContext, useState, type ReactNode } from 'react'
import { api, send } from './api'

export type User = { id: number; username: string; role: 'admin' | 'viewer'; disabled: boolean }
type Session = { user: User | null; needsSetup: boolean; requiresSetupKey: boolean }

const accountContext = createContext<User | null>(null)
const sessionKey = ['session']
const sessionPath = '/api/auth/session'

export function useAccount() {
  const user = useContext(accountContext)
  if (!user) throw new Error('A signed-in account is required.')
  return user
}

export async function signOut() {
  await api(sessionPath, { method: 'DELETE' })
  window.location.reload()
}

export function AccountGate({ children }: { children: ReactNode }) {
  const session = useQuery({
    queryKey: sessionKey,
    queryFn: ({ signal }) => api<Session>(sessionPath, { signal }),
    retry: false,
  })
  if (session.isPending) return <Center mih="100dvh"><Loader aria-label="Checking your session" /></Center>
  if (session.isError && !session.data) {
    return (
      <Center mih="100dvh" p="md">
        <Alert color="red" title="Could not connect to Meshara">
          <Stack align="flex-start">
            <Text size="sm">{session.error.message}</Text>
            <Button onClick={() => void session.refetch()}>Retry</Button>
          </Stack>
        </Alert>
      </Center>
    )
  }
  if (!session.data.user) return <SignIn key={String(session.data.needsSetup)} session={session.data} />
  return <accountContext.Provider value={session.data.user}>{children}</accountContext.Provider>
}

function SignIn({ session }: { session: Session }) {
  const client = useQueryClient()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [passwordConfirmation, setPasswordConfirmation] = useState('')
  const [attemptedSetup, setAttemptedSetup] = useState(false)
  const [setupKey, setSetupKey] = useState('')
  const setup = session.needsSetup
  const passwordsMatch = password === passwordConfirmation
  const submit = useMutation({
    mutationFn: () => setup
      ? send<Session>('/api/auth/setup', { username, password, passwordConfirmation, setupKey })
      : send<Session>(sessionPath, { username, password }),
    onSuccess: (data) => {
      client.removeQueries({ predicate: (query) => query.queryKey[0] !== sessionKey[0] })
      client.setQueryData(sessionKey, data)
    },
  })
  return (
    <Center className="account-screen" p="md">
      <Card w="100%" maw={430} padding="xl" withBorder>
        <form onSubmit={(event) => {
          event.preventDefault()
          if (setup && !passwordsMatch) {
            setAttemptedSetup(true)
            return
          }
          submit.mutate()
        }}>
          <Stack>
            <img src="/favicon.svg" alt="" width={44} height={44} />
            <div>
              <Title order={1} size="h2">{setup ? 'Set up Meshara' : 'Sign in to Meshara'}</Title>
              {setup && <Text size="sm" c="dimmed" mt={6}>Create the first administrator account for this catalog.</Text>}
            </div>
            <TextInput label="Username" autoComplete="username" autoCapitalize="none" maxLength={40}
              value={username} onChange={(event) => setUsername(event.currentTarget.value)} required />
            <PasswordInput label="Password" autoComplete={setup ? 'new-password' : 'current-password'}
              description={setup ? 'Use at least 12 characters.' : undefined}
              minLength={setup ? 12 : undefined} maxLength={72} value={password}
              onChange={(event) => setPassword(event.currentTarget.value)} required />
            {setup && (
              <PasswordInput label="Confirm password" autoComplete="new-password" maxLength={72}
                value={passwordConfirmation} onChange={(event) => setPasswordConfirmation(event.currentTarget.value)}
                error={attemptedSetup && !passwordsMatch ? 'Passwords do not match.' : undefined} required />
            )}
            {session.requiresSetupKey && (
              <PasswordInput label="Setup key" description="Enter the configured MESHARA_SETUP_KEY."
                value={setupKey} onChange={(event) => setSetupKey(event.currentTarget.value)} required />
            )}
            {submit.isError && <Alert color="red">{submit.error.message}</Alert>}
            <Button type="submit" loading={submit.isPending}>{setup ? 'Create administrator' : 'Sign in'}</Button>
          </Stack>
        </form>
      </Card>
    </Center>
  )
}
