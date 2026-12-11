import type { LucideProps } from '@/components/icons/reicon'
import { forwardRef } from 'react'

/** Gitea teacup mark (also used for Forgejo and Codeberg). */
export const GiteaIcon = forwardRef<SVGSVGElement, LucideProps>(
  ({ size = 24, ...props }, ref) => (
    <svg
      ref={ref}
      xmlns="http://www.w3.org/2000/svg"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="currentColor"
      {...props}
    >
      <path d="M2 6.5h15.5V13a6 6 0 0 1-6 6h-3.5a6 6 0 0 1-6-6V6.5Z" />
      <path
        fillRule="evenodd"
        d="M17.5 7.5h1.75a3.75 3.75 0 0 1 0 7.5h-2.4a7.4 7.4 0 0 0 .55-2h1.85a1.75 1.75 0 0 0 0-3.5H17.5v-2Z"
      />
      <rect x="1" y="20.25" width="18" height="1.75" rx=".875" />
    </svg>
  )
)

GiteaIcon.displayName = 'GiteaIcon'
