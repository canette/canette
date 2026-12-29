import type { VolumeType } from "@canette/types"

export const VOLUME_TYPE_LABELS: Record<VolumeType, string> = {
  pvc: "Persistent Volume",
  emptyDir: "Ephemeral (emptyDir)",
  configmap: "Config File",
}
