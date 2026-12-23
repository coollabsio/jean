import { convertServerFileSrc } from '@/lib/transport'
import { openImageGallery } from './ImageGallery'

interface ImageLightboxProps {
  /** File path to the image */
  src: string
  /** Alt text for accessibility */
  alt: string
  /** Thumbnail className */
  thumbnailClassName?: string
  /** Server that owns the image file; `undefined` means the active transport. */
  serverId: string | undefined
  /** With a session, the gallery shows every image of the session. */
  sessionId?: string
  /** Images to show when the session does not hold this one (e.g. unsent). */
  galleryPaths: string[]
}

/** An image thumbnail that opens the full-screen gallery at this image. */
export function ImageLightbox({
  src,
  alt,
  thumbnailClassName,
  serverId,
  sessionId,
  galleryPaths,
}: ImageLightboxProps) {
  return (
    <button
      type="button"
      onClick={() =>
        openImageGallery({
          sessionId,
          serverId,
          paths: galleryPaths,
          initialPath: src,
        })
      }
      className="cursor-pointer rounded-md focus:outline-none focus:ring-2 focus:ring-ring focus:ring-offset-2"
    >
      <img
        src={convertServerFileSrc(serverId, src)}
        alt={alt}
        className={thumbnailClassName}
        loading="lazy"
        decoding="async"
      />
    </button>
  )
}
