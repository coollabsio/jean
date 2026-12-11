import { forwardRef } from 'react'
import type { LucideProps } from '@/components/icons/reicon'

/** GitHub Copilot-style mark: a pilot head with goggles. */
export const CopilotIcon = forwardRef<SVGSVGElement, LucideProps>(
  ({ size = 24, ...props }, ref) => (
    <svg
      ref={ref}
      xmlns="http://www.w3.org/2000/svg"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      aria-label="GitHub Copilot"
      {...props}
    >
      <path
        d="M4 11.5 C4 7 7.5 4 12 4 C16.5 4 20 7 20 11.5 V16 C20 18.5 16.5 20.5 12 20.5 C7.5 20.5 4 18.5 4 16 Z"
        stroke="currentColor"
        strokeWidth={1.75}
        strokeLinejoin="round"
      />
      <path
        d="M6.5 9.5 C6.5 8 7.6 7.2 9 7.2 C10.4 7.2 11.2 8 11.2 9.5 C11.2 11 10.4 11.8 9 11.8 C7.6 11.8 6.5 11 6.5 9.5 Z M12.8 9.5 C12.8 8 13.6 7.2 15 7.2 C16.4 7.2 17.5 8 17.5 9.5 C17.5 11 16.4 11.8 15 11.8 C13.6 11.8 12.8 11 12.8 9.5 Z"
        fill="currentColor"
        fillOpacity={0.25}
        stroke="currentColor"
        strokeWidth={1.5}
      />
      <path
        d="M9.75 14.5 V16.25 M14.25 14.5 V16.25"
        stroke="currentColor"
        strokeWidth={1.75}
        strokeLinecap="round"
      />
    </svg>
  )
)

CopilotIcon.displayName = 'CopilotIcon'
