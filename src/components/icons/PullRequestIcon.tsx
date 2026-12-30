import { forwardRef, type SVGProps } from 'react'

type PullRequestIconProps = SVGProps<SVGSVGElement> & {
  size?: string | number
}

export const PullRequestIcon = forwardRef<SVGSVGElement, PullRequestIconProps>(
  ({ size = 24, ...props }, ref) => (
    <svg
      ref={ref}
      xmlns="http://www.w3.org/2000/svg"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      aria-hidden="true"
      {...props}
    >
      <g
        stroke="currentColor"
        strokeWidth="1.5"
        strokeLinecap="round"
        strokeLinejoin="round"
      >
        <circle cx="5" cy="5.5" r="2.75" />
        <circle cx="5" cy="18.5" r="2.75" />
        <circle cx="19" cy="18.5" r="2.75" />
        <path d="M5 8.25v7.5M19 15.75V9.5a4 4 0 0 0-4-4h-3.5M14.75 2.25 11.5 5.5l3.25 3.25" />
      </g>
    </svg>
  )
)

PullRequestIcon.displayName = 'PullRequestIcon'
