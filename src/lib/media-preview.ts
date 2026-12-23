import { convertProjectFileSrc, invokeForOptionalServer } from './transport'

/** Request an opaque URL on the file's server. Older servers only support inline previews. */
export async function mediaPreviewSrc(
  serverId: string | undefined,
  path: string
): Promise<string> {
  try {
    const id = await invokeForOptionalServer<string>(
      serverId,
      'open_media_preview',
      { path }
    )
    const key = `media-preview/${id}`
    const url = convertProjectFileSrc(serverId, key)
    if (url === key) throw new Error('Cannot connect to the file’s server.')
    return url
  } catch (error) {
    if (!String(error).includes('Unknown command')) throw error
    const { mimeType, data } = await invokeForOptionalServer<{
      mimeType: string
      data: string
    }>(serverId, 'read_file_base64', { path })
    return `data:${mimeType};base64,${data}`
  }
}
