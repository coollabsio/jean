import type { ExecutionMode, PermissionDenial } from '@/types/chat'

interface PermissionApprovalVisibilityParams {
  pendingDenialsCount: number
  isSending: boolean
  executionMode: ExecutionMode
  isCodexBackend: boolean
  /** A run is waiting for the answer (live request). */
  hasLiveRequest: boolean
}

/** Live request: the run waits on Jean MCP until the user answers. */
export function isLivePermissionRequest(denial: PermissionDenial): boolean {
  return denial.rpc_id != null
}

export function shouldShowPermissionApproval({
  pendingDenialsCount,
  isSending,
  executionMode,
  isCodexBackend,
  hasLiveRequest,
}: PermissionApprovalVisibilityParams): boolean {
  if (pendingDenialsCount === 0) return false
  // The run waits in its own mode, whatever the user selects for the next turn
  if (hasLiveRequest) return true
  if (executionMode === 'yolo') return false

  return !isSending || isCodexBackend
}

export function getCodexPermissionApprovalMode(
  currentMode: ExecutionMode,
  approveWithYolo: boolean
): ExecutionMode {
  return approveWithYolo ? 'yolo' : currentMode
}
