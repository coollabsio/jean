import { useMemo, useState, type ReactNode } from 'react'
import { useQueries } from '@tanstack/react-query'
import { Search } from '@/components/icons/reicon'
import { ProjectAvatar } from '@/components/projects/ProjectAvatar'
import { Checkbox } from '@/components/ui/checkbox'
import { PickerPopover } from '@/components/ui/picker-popover'
import { normalizeRepoKey } from '@/lib/repo-key'
import { invokeForServer } from '@/lib/transport'
import { gitProviderQueryOptions } from '@/services/git-provider'
import {
  projectOriginUrlsQueryKey,
  type OriginUrls,
} from '@/services/project-server-targets'
import { useProjectsStore } from '@/store/projects-store'
import type { Project } from '@/types/projects'
import { LOCAL_SERVER_ID } from '@/types/server-resource'

const serverIdOf = (project: Project) => project.serverId ?? LOCAL_SERVER_ID

/** `owner/repo` of each project, by project ID. */
function useRepoSlugs(projects: Project[], enabled: boolean) {
  const serverIds = useMemo(
    () => [...new Set(projects.map(serverIdOf))],
    [projects]
  )
  const queries = useQueries({
    queries: serverIds.map(serverId => ({
      queryKey: projectOriginUrlsQueryKey(serverId),
      queryFn: async () =>
        (await invokeForServer<OriginUrls>(
          serverId,
          'get_project_origin_urls'
        )) ?? {},
      enabled,
      staleTime: 1000 * 60 * 5,
      retry: false,
    })),
  })
  return (project: Project) => {
    const urls = queries[serverIds.indexOf(serverIdOf(project))]?.data
    const key = normalizeRepoKey(urls?.[project.resourceId ?? project.id] ?? '')
    return key?.slice(key.indexOf('/') + 1)
  }
}

/** Dropdown with search and checkboxes that sets the projects of the view. */
export function ProjectsPicker({
  projects,
  addedIds,
  align,
  onOpenChange,
  children,
}: {
  /** Every project that can be added */
  projects: Project[]
  addedIds: string[]
  align: 'center' | 'end'
  onOpenChange: (open: boolean) => void
  /** Trigger button */
  children: ReactNode
}) {
  const [open, setOpen] = useState(false)
  const [search, setSearch] = useState('')
  // The groups keep their content while the menu is open, so a row does not
  // jump to the other group under the pointer.
  const [initialIds, setInitialIds] = useState(addedIds)
  const toggle = useProjectsStore(state => state.toggleGitHubViewProject)
  const slugOf = useRepoSlugs(projects, open)
  const providers = useQueries({
    queries: projects.map(project => ({
      ...gitProviderQueryOptions(project.path, { projectId: project.id }),
      enabled: open,
    })),
  })
  const serverCount = new Set(projects.map(serverIdOf)).size

  const term = search.trim().toLowerCase()
  const shown = projects.filter((project, index) => {
    if (addedIds.includes(project.id) || initialIds.includes(project.id))
      return !term || project.name.toLowerCase().includes(term)
    const provider = providers[index]?.data?.provider
    if (provider && provider !== 'github') return false
    return (
      !term ||
      project.name.toLowerCase().includes(term) ||
      slugOf(project)?.toLowerCase().includes(term)
    )
  })
  const sections = [
    {
      label: 'In this view',
      items: shown.filter(project => initialIds.includes(project.id)),
    },
    {
      label: initialIds.length > 0 ? 'Other projects' : 'Your projects',
      items: shown.filter(project => !initialIds.includes(project.id)),
    },
  ]

  return (
    <PickerPopover
      open={open}
      onOpenChange={next => {
        setOpen(next)
        onOpenChange(next)
        setSearch('')
        setInitialIds(addedIds)
      }}
      title="Projects"
      description="Select the projects of the GitHub view"
      align={align}
      className="flex max-h-[min(28rem,var(--radix-popover-content-available-height))] w-96 flex-col p-0"
      // The view must not use keys typed in this menu for its own list.
      onKeyDown={event => event.stopPropagation()}
      trigger={children}
    >
      <div className="flex h-9 shrink-0 items-center gap-2 border-b border-border px-3 text-muted-foreground">
        <Search className="size-3.5 shrink-0" />
        <input
          type="text"
          value={search}
          onChange={event => setSearch(event.target.value)}
          placeholder="Search projects…"
          aria-label="Search projects"
          className="h-full min-w-0 flex-1 bg-transparent text-base text-foreground outline-none placeholder:text-muted-foreground md:text-sm"
        />
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto p-1">
        {sections.map(
          section =>
            section.items.length > 0 && (
              <section key={section.label} aria-label={section.label}>
                <div className="px-2 pt-1.5 pb-0.5 text-xs text-muted-foreground">
                  {section.label}
                </div>
                {section.items.map(project => (
                  <label
                    key={project.id}
                    className="flex h-10 cursor-pointer items-center gap-2 rounded-md px-2 text-sm hover:bg-accent md:h-8"
                  >
                    <Checkbox
                      checked={addedIds.includes(project.id)}
                      onCheckedChange={() => toggle(project.id)}
                      className="size-4"
                    />
                    <ProjectAvatar project={project} />
                    <span className="max-w-[60%] shrink-0 truncate">
                      {project.name}
                    </span>
                    <span className="ml-auto truncate pl-2 text-xs text-muted-foreground">
                      {[slugOf(project), serverCount > 1 && project.serverName]
                        .filter(Boolean)
                        .join(' · ')}
                    </span>
                  </label>
                ))}
              </section>
            )
        )}
        {shown.length === 0 && (
          <div className="px-2 py-6 text-center text-sm text-muted-foreground">
            {term ? 'No projects match your search' : 'No GitHub projects'}
          </div>
        )}
      </div>
    </PickerPopover>
  )
}
