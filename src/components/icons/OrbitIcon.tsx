import type { LucideProps } from '@/components/icons/reicon'
import { forwardRef } from 'react'

/** Official Orbit logo in one color. The second path is its shadow. */
export const OrbitIcon = forwardRef<SVGSVGElement, LucideProps>(
  ({ size = 24, ...props }, ref) => (
    <svg
      ref={ref}
      xmlns="http://www.w3.org/2000/svg"
      width={size}
      height={size}
      viewBox="0 0 11 11"
      fill="currentColor"
      shapeRendering="crispEdges"
      {...props}
    >
      <path d="M0 2h2v6H0zM2 0h6v2H2zM8 2h2v6H8zM2 8h6v2H2z" />
      <path
        opacity={0.45}
        d="M2 3h1v5H2zM1 8h1v1H1zM3 2h5v1H3zM8 1h1v1H8zM10 3h1v6h-1zM9 8h1v1H9zM3 10h6v1H3zM8 9h1v1H8z"
      />
    </svg>
  )
)

OrbitIcon.displayName = 'OrbitIcon'
