import { Server } from '@/components/icons/reicon'
import { DropdownMenuSeparator } from '@/components/ui/dropdown-menu'
import { formatBytes } from '@/lib/format-bytes'
import { useSystemResources } from '@/services/system-resources'
import { DetailsRow, DetailsRows } from './DetailsRow'

/**
 * Details menu section: CPU and memory of the server that runs the session.
 * Render it only inside the open menu, because it polls while mounted.
 */
export function ServerResourceUsage({ serverId }: { serverId?: string }) {
  const { data, isError } = useSystemResources(serverId)
  if (isError) return null

  const memoryPercent = data?.memoryTotal
    ? Math.round((data.memoryUsed / data.memoryTotal) * 100)
    : 0

  return (
    <>
      <DetailsRows testId="thread-details-resources">
        <DetailsRow
          Icon={Server}
          label="CPU"
          value={data ? `${Math.round(data.cpuPercent)}%` : '–'}
        />
        <DetailsRow
          label="Memory"
          value={
            data
              ? `${formatBytes(data.memoryUsed)} / ${formatBytes(data.memoryTotal)} (${memoryPercent}%)`
              : '–'
          }
        />
      </DetailsRows>
      <DropdownMenuSeparator />
    </>
  )
}
