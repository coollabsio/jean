import { RemoteConnectionsDialog } from './RemoteConnectionsDialog'

/** Full-screen server picker for the iOS shell before any remote is selected. */
export function RemoteOnlyConnectScreen() {
  return (
    <div className="flex h-svh flex-col items-center justify-center bg-background p-6 text-center">
      <h1 className="text-lg font-medium">Connect to Jean</h1>
      <p className="mt-2 max-w-sm text-sm text-muted-foreground">
        This device runs the Jean interface and talks to a Jean server you
        choose. Add a server URL and access token, then connect. You can save
        more than one and switch between them.
      </p>
      <RemoteConnectionsDialog
        open
        showTrigger={false}
        onOpenChange={() => undefined}
      />
    </div>
  )
}
