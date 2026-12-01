import { FolderPlus, Sparkles } from '@/components/icons/reicon'
import { ActionRow } from './ActionRow'
import { cliLabel, type CliType } from './cli-setup-flows'

interface SuccessStepProps {
  readyClis: CliType[]
  busy: boolean
  onAddProject: () => void
  onTour: () => void
}

export function SuccessStep({
  readyClis,
  busy,
  onAddProject,
  onTour,
}: SuccessStepProps) {
  return (
    <div className="space-y-3">
      {readyClis.length > 0 && (
        <p className="text-xs text-muted-foreground">
          Ready: {readyClis.map(cliLabel).join(', ')}
        </p>
      )}
      <div className="space-y-0.5">
        <ActionRow
          icon={FolderPlus}
          title="Add a project"
          hint="Open a git repository"
          onClick={onAddProject}
          disabled={busy}
        />
        <ActionRow
          icon={Sparkles}
          title="Take the tour"
          hint="See the main features"
          onClick={onTour}
          disabled={busy}
        />
      </div>
    </div>
  )
}
