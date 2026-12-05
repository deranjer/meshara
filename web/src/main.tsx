import '@mantine/core/styles.css'
import './styles.css'
import {
  ActionIcon, Alert, AppShell, Avatar, Badge, Burger, Button, Card, Container, Group, Loader, MantineProvider,
  Menu, NavLink, Overlay, Select, SimpleGrid, Stack, Text, TextInput, Title, Tooltip, UnstyledButton, createTheme, useComputedColorScheme, useMantineColorScheme,
} from '@mantine/core'
import { useDisclosure, useMediaQuery } from '@mantine/hooks'
import { IconArrowLeft, IconBox, IconChevronUp, IconFile, IconFolders, IconLogout, IconMoon, IconSearch, IconSettings, IconSun, IconUpload, IconUserCog, IconLayoutSidebarLeftCollapse, IconLayoutSidebarLeftExpand } from '@tabler/icons-react'
import { QueryClient, QueryClientProvider, useMutation, useQuery } from '@tanstack/react-query'
import { Link, Outlet, RouterProvider, createRootRoute, createRoute, createRouter, useRouterState } from '@tanstack/react-router'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { api, type Library, type Project } from './api'
import { FileThumbnail } from './FileThumbnail'
import { AccountGate, signOut, useAccount } from './Account'
import { Libraries } from './Libraries'
import { BuildPlateSettings } from './BuildPlates'
import { MCPConnections, MCPConsent } from './MCPConnections'
import { FullPagePreview } from './Preview'
import { ImportPage } from './ImportPage'
import { ProjectPage } from './ProjectPage'
import { printStatusOptions as statuses } from './ProjectFields'
import { Users } from './Users'

const theme = createTheme({
  primaryColor: 'teal',
  defaultRadius: 'md',
  fontFamily: 'Inter, system-ui, sans-serif',
  headings: { fontFamily: 'Inter, system-ui, sans-serif', fontWeight: '750' },
})

function Shell() {
  const [opened, mobile] = useDisclosure()
  const [collapsed, desktop] = useDisclosure()
  const compact = useMediaQuery('(min-width: 48em)') && collapsed
  const path = useRouterState({ select: (state) => state.location.pathname })
  const fullPreview = /^\/projects\/[^/]+\/preview\/[^/]+\/?$/.test(path)
  const account = useAccount()
  const scheme = useComputedColorScheme('light')
  const { setColorScheme } = useMantineColorScheme()
  const themeLabel = scheme === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'
  const admin = account.role === 'admin'
  const logout = useMutation({ mutationFn: signOut })
  const catalog = path === '/' || path.startsWith('/projects/')
  const navigation = [
    { label: 'Catalog', to: '/' as const, active: catalog, icon: IconBox },
    { label: 'Libraries', to: '/libraries' as const, active: path === '/libraries', icon: IconFolders },
    { label: 'Settings', to: '/settings' as const, active: path === '/settings', icon: IconSettings },
  ]
  return (
    <AppShell header={{ height: 60 }}
      navbar={{ width: compact ? 68 : 244, breakpoint: 'sm', collapsed: { mobile: !opened || fullPreview, desktop: fullPreview } }}>
      <AppShell.Header className="top-navbar">
        <Group component="nav" aria-label="Top navigation" h="100%" px="md" justify="space-between" wrap="nowrap">
          <Group gap="sm" wrap="nowrap">
          {!fullPreview && <Burger hiddenFrom="sm" opened={opened} onClick={mobile.toggle} size="sm" aria-label={opened ? 'Close navigation' : 'Open navigation'}
            aria-controls="primary-navigation" aria-expanded={opened} />}
          <Link className="brand" to="/" onClick={mobile.close}><img src="/favicon.svg" alt="" width={28} height={28} />Meshara</Link>
          </Group>
          <Group gap="xs" wrap="nowrap">
            <Tooltip label={themeLabel}>
              <ActionIcon variant="default" size="lg" aria-label={themeLabel} onClick={() => setColorScheme(scheme === 'dark' ? 'light' : 'dark')}>
                {scheme === 'dark' ? <IconSun size={19} /> : <IconMoon size={19} />}
              </ActionIcon>
            </Tooltip>
            {admin && <Button renderRoot={(props) => <Link {...props} to="/import" search={{}} />} onClick={mobile.close}
              leftSection={<IconUpload size={17} />}>Import</Button>}
          </Group>
        </Group>
      </AppShell.Header>
      {opened && !fullPreview && <Overlay hiddenFrom="sm" fixed zIndex={99} backgroundOpacity={0.25} onClick={mobile.close} />}
      <AppShell.Navbar className="app-sidebar" onKeyDown={(event) => { if (event.key === 'Escape') mobile.close() }}>
        <AppShell.Section className="sidebar-top" visibleFrom="sm">
          <Group justify={compact ? 'center' : 'flex-end'} wrap="nowrap">
            <Tooltip label={compact ? 'Expand sidebar' : 'Collapse sidebar'} position="right">
              <ActionIcon variant="subtle" color="gray" onClick={desktop.toggle} aria-label={compact ? 'Expand sidebar' : 'Collapse sidebar'}>
                {compact ? <IconLayoutSidebarLeftExpand size={19} /> : <IconLayoutSidebarLeftCollapse size={19} />}
              </ActionIcon>
            </Tooltip>
          </Group>
        </AppShell.Section>
        <AppShell.Section grow className="sidebar-navigation">
          <Stack id="primary-navigation" component="nav" aria-label="Primary navigation" gap={4}>
            {navigation.map(({ label, to, active, icon: Icon }) => (
              <Tooltip key={to} label={label} position="right" disabled={!compact}>
                <NavLink component={Link} to={to} onClick={mobile.close} active={active} variant="light"
                  aria-current={active ? 'page' : undefined} aria-label={label} label={compact ? undefined : label}
                  className={compact ? 'sidebar-link sidebar-link-compact' : 'sidebar-link'} leftSection={<Icon size={20} stroke={1.7} />} />
              </Tooltip>
            ))}
            {admin && (
              <>
                {compact ? <div className="sidebar-divider" /> : <Text className="sidebar-section-label" size="xs" c="dimmed" fw={600}>Administration</Text>}
                <Tooltip label="Users" position="right" disabled={!compact}>
                  <NavLink component={Link} to="/users" onClick={mobile.close} active={path === '/users'} variant="light"
                    aria-current={path === '/users' ? 'page' : undefined} aria-label="Users" label={compact ? undefined : 'Users'}
                    className={compact ? 'sidebar-link sidebar-link-compact' : 'sidebar-link'} leftSection={<IconUserCog size={20} stroke={1.7} />} />
                </Tooltip>
              </>
            )}
          </Stack>
        </AppShell.Section>
        <AppShell.Section className="sidebar-footer">
          <Menu position={compact ? 'right-end' : 'top-start'} withinPortal>
            <Menu.Target>
              <UnstyledButton className={compact ? 'sidebar-account sidebar-account-compact' : 'sidebar-account'} aria-label="Account menu">
                <Avatar name={account.username} color="teal" size="sm" aria-hidden />
                {!compact && (
                  <>
                    <div className="sidebar-account-text">
                      <Text truncate size="sm" fw={650}>{account.username}</Text>
                      <Text size="xs" c="dimmed">{admin ? 'Administrator' : 'Viewer'}</Text>
                    </div>
                    <IconChevronUp size={16} aria-hidden />
                  </>
                )}
              </UnstyledButton>
            </Menu.Target>
            <Menu.Dropdown>
              <Menu.Label>{account.username}</Menu.Label>
              <Menu.Item leftSection={<IconLogout size={17} />} onClick={() => logout.mutate()} disabled={logout.isPending}>Sign out</Menu.Item>
            </Menu.Dropdown>
          </Menu>
        </AppShell.Section>
      </AppShell.Navbar>
      <AppShell.Main>
        <Container size={fullPreview ? '100%' : 'xl'} py={fullPreview ? 'md' : 'xl'}>
          {logout.isError && <Alert color="red" mb="md" title="Could not sign out">{logout.error.message}</Alert>}
          <Outlet />
        </Container>
      </AppShell.Main>
    </AppShell>
  )
}

const sorts = [
  { value: 'title', label: 'Name A–Z' },
  { value: 'title-desc', label: 'Name Z–A' },
  { value: 'newest', label: 'Recently added' },
  { value: 'files', label: 'Most files' },
]
const formats = '3mf stl obj step stp igs iges ply amf off fbx blend gltf glb sc scad f3d fcstd sldprt sldasm ipt x_t 3ds dae wrl gcode gco bgcode ctb goo'.split(' ')

type CatalogSearch = { q?: string; library?: number; tag?: string; collection?: string; status?: string; format?: string; sort?: string; page?: number }

function catalogSearch(search: Record<string, unknown>): CatalogSearch {
  const limit = (key: string, length: number) => {
    const value = search[key]
    return value == null || typeof value === 'object' ? undefined : String(value).slice(0, length) || undefined
  }
  const library = Number(search.library)
  const page = Number(search.page)
  return {
    q: limit('q', 240), tag: limit('tag', 240), collection: limit('collection', 240),
    status: statuses.find((item) => item.value === search.status)?.value,
    sort: sorts.find((item) => item.value !== 'title' && item.value === search.sort)?.value,
    format: formats.find((item) => item === search.format),
    library: Number.isSafeInteger(library) && library > 0 ? library : undefined,
    page: Number.isSafeInteger(page) && page > 0 && page <= 21_474_836 ? page : undefined,
  }
}

function Catalog() {
  const admin = useAccount().role === 'admin'
  const filters = indexRoute.useSearch()
  const navigate = indexRoute.useNavigate()
  const { q: term = '', library, tag, collection, status, format, sort, page = 0 } = filters
  const setFilters = (patch: Partial<CatalogSearch>, replace = false) =>
    void navigate({ search: { ...filters, page: undefined, ...patch }, replace })
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries({ q: term, library, tag, collection, status, format, sort, offset: page * 100 })) {
    if (value) params.set(key, String(value))
  }
  const projects = useQuery({
    queryKey: ['projects', params.toString()],
    queryFn: ({ signal }) => api<{ projects: Project[] }>(`/api/projects?${params}`, { signal }),
  })
  const facets = useQuery({
    queryKey: ['projects', 'facets', library],
    queryFn: ({ signal }) => api<{ tags: string[]; collections: string[] }>(`/api/project-facets?library=${library ?? 0}`, { signal }),
  })
  const libraries = useQuery({
    queryKey: ['libraries'],
    queryFn: ({ signal }) => api<{ libraries: Library[] }>('/api/libraries', { signal }),
  })
  const items = projects.data?.projects || []
  const filtered = !!(term || library || tag || collection || status || format)
  const options = (values: string[] | undefined, selected: string | undefined) =>
    [...new Set([...(values ?? []), ...(selected ? [selected] : [])])]
  return (
    <Stack gap="lg">
      <div className="page-heading">
        <Title order={1}>Project catalog</Title>
        <Text c="dimmed" mt={4}>Browse models, slicer projects, and print notes.</Text>
      </div>
      <TextInput
        aria-label="Search projects" placeholder="Search titles, filenames, tags, or notes"
        leftSection={<IconSearch size={18} />} size="md" value={term} maxLength={240}
        onChange={(event) => setFilters({ q: event.currentTarget.value || undefined }, true)}
      />
      <SimpleGrid cols={{ base: 2, sm: 3, lg: 6 }}>
        <Select label="Library" placeholder="All libraries" clearable value={library ? String(library) : null}
          data={(libraries.data?.libraries ?? []).map((entry) => ({ value: String(entry.id), label: entry.name }))}
          onChange={(value) => setFilters({ library: value ? Number(value) : undefined, tag: undefined, collection: undefined })} />
        <Select label="Tag" placeholder="All tags" searchable clearable data={options(facets.data?.tags, tag)} value={tag ?? null}
          onChange={(value) => setFilters({ tag: value ?? undefined })} />
        <Select label="Collection" placeholder="All collections" searchable clearable data={options(facets.data?.collections, collection)}
          value={collection ?? null} onChange={(value) => setFilters({ collection: value ?? undefined })} />
        <Select label="Print status" placeholder="All statuses" clearable data={statuses} value={status ?? null}
          onChange={(value) => setFilters({ status: value ?? undefined })} />
        <Select label="Format" placeholder="All formats" searchable clearable value={format ?? null}
          data={formats.map((value) => ({ value, label: value.toUpperCase() }))} onChange={(value) => setFilters({ format: value ?? undefined })} />
        <Select label="Sort by" allowDeselect={false} data={sorts} value={sort ?? 'title'}
          onChange={(value) => setFilters({ sort: value === 'title' ? undefined : value ?? undefined })} />
      </SimpleGrid>
      {projects.isPending && <Loader size="sm" aria-label="Loading projects" />}
      {projects.isError && <Alert color="red" title="Could not load projects">{projects.error.message}</Alert>}
      {projects.isSuccess && items.length === 0 && (
        <Card className="empty-state" withBorder padding="xl">
          <Stack align="center" gap="sm">
            <IconFolders size={38} aria-hidden />
            <Title order={2} size="h3">{filtered ? 'No matching projects' : 'Your catalog is empty'}</Title>
            {filtered ? <Button variant="light" onClick={() => void navigate({ search: { sort } })}>Clear filters</Button> :
              <Button component={Link} to="/libraries">{admin ? 'Manage libraries' : 'View libraries'}</Button>}
          </Stack>
        </Card>
      )}
      {items.length > 0 && (
        <SimpleGrid cols={{ base: 1, xs: 2, md: 3, xl: 4 }}>
          {items.map((project) => (
            <Card withBorder className="project-card" key={project.id} padding="md">
              <Card.Section className="project-cover">
                <Link to="/projects/$id" params={{ id: String(project.id) }} aria-label={project.title}>
                  <FileThumbnail fileId={project.previewFileId} format={project.coverIcon || project.formats?.[0]} size={52} />
                </Link>
              </Card.Section>
              <Stack gap={7} mt="sm" className={project.formats?.length ? 'project-card-with-formats' : undefined}>
                <Link className="project-title" to="/projects/$id" params={{ id: String(project.id) }}>{project.title}</Link>
                <Group gap="xs" c="dimmed">
                  <Text size="sm">{libraries.data?.libraries.find((library) => library.id === project.libraryId)?.name}</Text>
                  <Group gap={4} wrap="nowrap"><IconFile size={14} aria-hidden /><Text size="sm">{project.fileCount} {project.fileCount === 1 ? 'file' : 'files'}</Text></Group>
                </Group>
                {!!project.tags.length && <Group gap={4}>{project.tags.map((tag) => (
                  <Badge key={tag} renderRoot={(props) => <Link {...props} to="/" search={{ ...filters, tag, page: undefined }} />}
                    className="catalog-filter-chip" aria-label={`Filter by tag ${tag}`} variant="light">{tag}</Badge>
                ))}</Group>}
                {project.matchedFiles?.map((name) => <Text size="xs" className="file-path" key={name}>{name}</Text>)}
              </Stack>
              {!!project.formats?.length && (
                <div className="project-format-chips" aria-label="File formats">
                  {project.formats.map((format) => (
                    <Badge key={format} renderRoot={(props) => <Link {...props} to="/" search={{ ...filters, format, page: undefined }} />}
                      className="catalog-filter-chip" aria-label={`Filter by format ${format.toUpperCase()}`}
                      size="xs" variant="outline">{format.toUpperCase()}</Badge>
                  ))}
                </div>
              )}
            </Card>
          ))}
        </SimpleGrid>
      )}
      {(page > 0 || items.length === 100) && (
        <Group justify="center">
          <Button variant="light" disabled={page === 0} onClick={() => setFilters({ page: page - 1 || undefined })}>Previous</Button>
          <Text size="sm">Page {page + 1}</Text>
          <Button variant="light" disabled={items.length < 100} onClick={() => setFilters({ page: page + 1 })}>Next</Button>
        </Group>
      )}
    </Stack>
  )
}

const rootRoute = createRootRoute({ component: () => <AccountGate><Shell /></AccountGate> })
const indexRoute = createRoute({ getParentRoute: () => rootRoute, path: '/', validateSearch: catalogSearch, component: Catalog })
const librariesRoute = createRoute({ getParentRoute: () => rootRoute, path: '/libraries', component: Libraries })
const usersRoute = createRoute({ getParentRoute: () => rootRoute, path: '/users', component: Users })
const settingsRoute = createRoute({ getParentRoute: () => rootRoute, path: '/settings',
  component: () => <Stack gap="lg"><BuildPlateSettings /><MCPConnections /></Stack>,
})
const mcpConsentRoute = createRoute({ getParentRoute: () => rootRoute, path: '/oauth/authorize', component: MCPConsent })
const previewRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/projects/$id/preview/$fileId',
  validateSearch: (search: Record<string, unknown>): { plate?: number; revision?: string } => {
    const plate = Number(search.plate)
    const revision = typeof search.revision === 'string' ? search.revision : undefined
    return { plate: Number.isSafeInteger(plate) && plate > 0 ? plate : undefined, revision }
  },
  component: () => {
    const { id, fileId } = previewRoute.useParams()
    const { plate, revision } = previewRoute.useSearch()
    return <FullPagePreview key={`${id}/${fileId}/${plate ?? 0}/${revision ?? ''}`} projectId={id} fileId={fileId} initialPlate={plate} revision={revision} />
  },
})
const importRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/import',
  validateSearch: (search: Record<string, unknown>): { library?: string } => ({
    library: /^\d+$/.test(String(search.library ?? '')) ? String(search.library) : undefined,
  }),
  component: () => <ImportPage libraryId={importRoute.useSearch().library} />,
})
const projectRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/projects/$id',
  component: () => {
    const { id } = projectRoute.useParams()
    const canEdit = useAccount().role === 'admin'
    return (
      <Stack gap="md">
        <Group><Button component={Link} to="/" variant="subtle" leftSection={<IconArrowLeft size={16} />}>Catalog</Button></Group>
        <ProjectPage key={id} id={Number(id)} canEdit={canEdit} />
      </Stack>
    )
  },
})
const router = createRouter({ routeTree: rootRoute.addChildren([indexRoute, librariesRoute, usersRoute, settingsRoute, importRoute, projectRoute, previewRoute, mcpConsentRoute]) })
declare module '@tanstack/react-router' { interface Register { router: typeof router } }
const queryClient = new QueryClient()
const root = document.getElementById('root')
if (!root) throw new Error('Root element is missing.')

createRoot(root).render(
  <StrictMode>
    <MantineProvider theme={theme} defaultColorScheme="auto">
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </MantineProvider>
  </StrictMode>,
)
