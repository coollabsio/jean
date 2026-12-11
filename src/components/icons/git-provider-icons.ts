import type { ComponentType } from 'react'
import { Github, type LucideProps } from '@/components/icons/reicon'
import { GitLabIcon } from '@/components/icons/GitLabIcon'
import { GiteaIcon } from '@/components/icons/GiteaIcon'
import type { GitProvider } from '@/types/provider'

/** Brand mark for each git provider. */
export const GIT_PROVIDER_ICONS: Record<
  GitProvider,
  ComponentType<LucideProps>
> = {
  github: Github,
  gitlab: GitLabIcon,
  gitea: GiteaIcon,
}
