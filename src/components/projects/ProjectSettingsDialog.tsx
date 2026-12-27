import { useState, useCallback } from 'react'
import {
  Bot,
  Settings,
  Plug,
  FileJson,
  Cable,
  Wand2,
} from '@/components/icons/reicon'
import { ModalCloseButton } from '@/components/ui/modal-close-button'
import { SettingsPage } from '@/components/preferences/SettingsPage'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Sidebar,
  SidebarContent,
  SidebarGroup,
  SidebarGroupContent,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
} from '@/components/ui/sidebar'
import { useProjectsStore } from '@/store/projects-store'
import { useProjects } from '@/services/projects'
import { GeneralPane } from './panes/GeneralPane'
import { McpServersPane } from './panes/McpServersPane'
import { JeanJsonPane } from './panes/JeanJsonPane'
import { AutoFixPane } from './panes/AutoFixPane'
import { IntegrationsPane } from './panes/IntegrationsPane'
import { MagicPromptsPane } from '@/components/preferences/panes/MagicPromptsPane'
import { cn } from '@/lib/utils'

type ProjectSettingsPane =
  | 'general'
  | 'integrations'
  | 'mcp-servers'
  | 'jean-json'
  | 'auto-fix'
  | 'magic-prompts'

const navigationItems = [
  { id: 'general' as const, name: 'General', icon: Settings },
  { id: 'integrations' as const, name: 'Integrations', icon: Cable },
  { id: 'auto-fix' as const, name: 'Mr. Robot', icon: Bot },
  { id: 'magic-prompts' as const, name: 'Magic Prompts', icon: Wand2 },
  { id: 'mcp-servers' as const, name: 'MCP Servers', icon: Plug },
  { id: 'jean-json' as const, name: 'Jean.json', icon: FileJson },
]

const getPaneTitle = (pane: ProjectSettingsPane): string => {
  switch (pane) {
    case 'general':
      return 'General'
    case 'integrations':
      return 'Integrations'
    case 'auto-fix':
      return 'Mr. Robot'
    case 'magic-prompts':
      return 'Magic Prompts'
    case 'mcp-servers':
      return 'MCP Servers'
    case 'jean-json':
      return 'Jean.json'
  }
}

export function ProjectSettingsDialog() {
  const {
    projectSettingsDialogOpen,
    projectSettingsProjectId,
    projectSettingsInitialPane,
    closeProjectSettings,
  } = useProjectsStore()

  if (!projectSettingsDialogOpen) return null

  return (
    <ProjectSettingsDialogContent
      projectId={projectSettingsProjectId}
      initialPane={projectSettingsInitialPane}
      onClose={closeProjectSettings}
    />
  )
}

function ProjectSettingsDialogContent({
  projectId,
  initialPane,
  onClose,
}: {
  projectId: string | null
  initialPane: string | null
  onClose: () => void
}) {
  const validInitialPane =
    initialPane && navigationItems.some(item => item.id === initialPane)
      ? (initialPane as ProjectSettingsPane)
      : 'general'
  const [activePane, setActivePane] =
    useState<ProjectSettingsPane>(validInitialPane)

  const { data: projects = [] } = useProjects()
  const project = projects.find(p => p.id === projectId)

  const handleOpenChange = useCallback(
    (open: boolean) => {
      if (!open) onClose()
    },
    [onClose]
  )

  const safeProjectId = projectId ?? ''
  const projectPath = project?.path ?? ''

  return (
    <SettingsPage
      open
      onOpenChange={handleOpenChange}
      title={`Project Settings — ${project?.name ?? 'Project'}`}
    >
      <SidebarProvider className="!min-h-0 !h-full items-stretch overflow-hidden">
        <Sidebar
          collapsible="none"
          className="hidden md:flex border-r border-border"
        >
          <div
            className="flex h-14 shrink-0 items-center px-4 text-sm font-semibold"
            data-drag-region
            data-settings-title
          >
            Project settings
          </div>
          <SidebarContent>
            <SidebarGroup>
              <SidebarGroupContent>
                <SidebarMenu>
                  {navigationItems.map(item => (
                    <SidebarMenuItem key={item.id}>
                      <SidebarMenuButton
                        asChild
                        isActive={activePane === item.id}
                      >
                        <button
                          type="button"
                          onClick={() => setActivePane(item.id)}
                          className="w-full"
                        >
                          <item.icon />
                          <span>{item.name}</span>
                        </button>
                      </SidebarMenuButton>
                    </SidebarMenuItem>
                  ))}
                </SidebarMenu>
              </SidebarGroupContent>
            </SidebarGroup>
          </SidebarContent>
        </Sidebar>

        <main className="flex flex-1 flex-col overflow-hidden">
          <header
            data-drag-region
            className="box-content flex h-14 shrink-0 items-center gap-2 pt-[var(--safe-area-top)]"
          >
            <div className="flex flex-1 items-center gap-2 px-4">
              {/* Mobile: the pane menu is the page title */}
              <Select
                value={activePane}
                onValueChange={v => setActivePane(v as ProjectSettingsPane)}
              >
                <SelectTrigger
                  aria-label="Settings page"
                  className="md:hidden h-9 w-auto min-w-0 gap-1.5 border-0 bg-transparent px-1 text-lg font-medium shadow-none dark:bg-transparent"
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {navigationItems.map(item => (
                    <SelectItem key={item.id} value={item.id}>
                      {item.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <ModalCloseButton
                size="lg"
                className="ml-auto md:hidden"
                onClick={() => handleOpenChange(false)}
              />
              <ModalCloseButton
                className="hidden md:inline-flex ml-auto"
                onClick={() => handleOpenChange(false)}
              />
            </div>
          </header>

          <div className="min-h-0 flex-1 overflow-y-auto px-4 sm:px-8">
            {safeProjectId && projectPath && (
              <div
                key={activePane}
                className={cn(
                  'mx-auto flex w-full min-w-0 flex-col gap-10 pt-2 pb-[calc(var(--safe-area-bottom)+2.5rem)] md:py-10',
                  activePane === 'magic-prompts'
                    ? 'max-w-[1200px]'
                    : 'max-w-[760px]'
                )}
              >
                <h1 className="hidden text-[30px] leading-9 font-medium tracking-tight text-foreground md:block">
                  {getPaneTitle(activePane)}
                </h1>
                {activePane === 'general' && (
                  <GeneralPane
                    projectId={safeProjectId}
                    projectPath={projectPath}
                  />
                )}
                {activePane === 'mcp-servers' && (
                  <McpServersPane
                    projectId={safeProjectId}
                    projectPath={projectPath}
                  />
                )}
                {activePane === 'integrations' && (
                  <IntegrationsPane projectId={safeProjectId} />
                )}
                {activePane === 'auto-fix' && (
                  <AutoFixPane key={safeProjectId} projectId={safeProjectId} />
                )}
                {activePane === 'magic-prompts' && (
                  <MagicPromptsPane projectId={safeProjectId} />
                )}
                {activePane === 'jean-json' && (
                  <JeanJsonPane
                    projectId={safeProjectId}
                    projectPath={projectPath}
                  />
                )}
              </div>
            )}
          </div>
        </main>
      </SidebarProvider>
    </SettingsPage>
  )
}
