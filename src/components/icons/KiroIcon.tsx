import { forwardRef } from 'react'
import type { LucideProps } from '@/components/icons/reicon'

export const KiroIcon = forwardRef<SVGSVGElement, LucideProps>(
  ({ size = 24, ...props }, ref) => (
    <svg
      ref={ref}
      xmlns="http://www.w3.org/2000/svg"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      aria-label="Kiro"
      {...props}
    >
      <path
        d="M12 2 L21 7 V17 L12 22 L3 17 V7 Z"
        fill="currentColor"
        fillOpacity={0.2}
      />
      <path
        d="M13 6 L8 13 H11.5 L10.5 18 L15.5 11 H12 L13 6 Z"
        fill="currentColor"
      />
    </svg>
  )
)

KiroIcon.displayName = 'KiroIcon'
