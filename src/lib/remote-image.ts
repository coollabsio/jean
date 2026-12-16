/**
 * Remote images in chat load only after a click. A reply must not make Jean
 * contact a site by itself: the URL can carry data (prompt injection) or
 * act as a tracking pixel.
 */

// Images the user chose to load in this app session. Kept outside React so
// a message that remounts (virtualized list, session switch) keeps them.
const loadedRemoteImages = new Set<string>()

/** True for an absolute or protocol-relative web URL on another origin. */
export function isRemoteUrl(src: string | undefined): boolean {
  if (!src || !/^(https?:)?\/\//i.test(src)) return false
  try {
    return new URL(src, window.location.href).origin !== window.location.origin
  } catch {
    return true
  }
}

export function isRemoteImageLoaded(src: string | undefined): boolean {
  return Boolean(src && loadedRemoteImages.has(src))
}

export function markRemoteImageLoaded(src: string): void {
  loadedRemoteImages.add(src)
}
