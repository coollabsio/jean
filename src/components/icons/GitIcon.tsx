import { forwardRef, type SVGProps } from 'react'

type GitIconProps = SVGProps<SVGSVGElement> & {
  size?: string | number
}

/** A git branch in a square, for features of every git provider. */
export const GitIcon = forwardRef<SVGSVGElement, GitIconProps>(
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
        <rect x="2.25" y="2.25" width="19.5" height="19.5" rx="5" />
        <path d="M8.5 9v6M15.5 10c0 2-1.5 2.6-3.5 2.6-2 0-3.5.4-3.5 2.4" />
      </g>
      <g fill="currentColor">
        <circle cx="8.5" cy="7.75" r="1.75" />
        <circle cx="8.5" cy="16.25" r="1.75" />
        <circle cx="15.5" cy="8.75" r="1.75" />
      </g>
    </svg>
  )
)

GitIcon.displayName = 'GitIcon'
