/**
 * Read the text inside macOS clipping files. Finder makes a `.textClipping`
 * when you drag selected text to a folder, and a `.webloc` when you drag a
 * link. Both are property lists, not text files.
 */

const CLIPPING_EXTENSIONS = ['.textclipping', '.webloc']

/** UTI-Data keys of a text clipping, best first. */
const TEXT_KEYS = [
  'public.utf8-plain-text',
  'public.plain-text',
  'public.utf16-plain-text',
]

export function isClippingFilename(filename: string): boolean {
  const name = filename.toLowerCase()
  return CLIPPING_EXTENSIONS.some(ext => name.endsWith(ext))
}

type PlistValue =
  | string
  | number
  | boolean
  | null
  | Uint8Array
  | PlistValue[]
  | { [key: string]: PlistValue }

/** Parse a binary property list (`bplist00`). Throws on a malformed file. */
function parseBinaryPlist(bytes: Uint8Array): PlistValue {
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength)
  const trailer = bytes.length - 32
  if (trailer < 8) throw new Error('Property list is too short')
  const offsetSize = bytes[trailer + 6] ?? 0
  const refSize = bytes[trailer + 7] ?? 0
  const objectCount = Number(view.getBigUint64(trailer + 8))
  const topObject = Number(view.getBigUint64(trailer + 16))
  const offsetTable = Number(view.getBigUint64(trailer + 24))

  const uint = (at: number, size: number): number => {
    let value = 0
    for (let i = 0; i < size; i++) value = value * 256 + (bytes[at + i] ?? 0)
    return value
  }

  const parse = (ref: number, depth: number): PlistValue => {
    if (ref >= objectCount || depth > 32) {
      throw new Error('Malformed property list')
    }
    let at = uint(offsetTable + ref * offsetSize, offsetSize)
    const marker = bytes[at++] ?? 0
    const type = marker >> 4
    let count = marker & 0x0f

    if (type === 0x0) {
      if (marker === 0x08) return false
      if (marker === 0x09) return true
      return null
    }
    if (type === 0x1) return uint(at, 1 << count)
    if (type === 0x2) {
      return count === 2 ? view.getFloat32(at) : view.getFloat64(at)
    }
    if (type === 0x3) return view.getFloat64(at)

    if (count === 0x0f) {
      const intMarker = bytes[at++] ?? 0
      const size = 1 << (intMarker & 0x0f)
      count = uint(at, size)
      at += size
    }

    switch (type) {
      case 0x4:
        return bytes.slice(at, at + count)
      case 0x5:
        return new TextDecoder('latin1').decode(bytes.subarray(at, at + count))
      case 0x6:
        return new TextDecoder('utf-16be').decode(
          bytes.subarray(at, at + count * 2)
        )
      case 0xa: {
        const items: PlistValue[] = []
        for (let i = 0; i < count; i++) {
          items.push(parse(uint(at + i * refSize, refSize), depth + 1))
        }
        return items
      }
      case 0xd: {
        const dict: Record<string, PlistValue> = {}
        for (let i = 0; i < count; i++) {
          const key = parse(uint(at + i * refSize, refSize), depth + 1)
          const value = parse(
            uint(at + (count + i) * refSize, refSize),
            depth + 1
          )
          if (typeof key === 'string') dict[key] = value
        }
        return dict
      }
      default:
        return null
    }
  }

  return parse(topObject, 0)
}

/** Parse the keys this file needs from an XML property list. */
function parseXmlPlist(text: string): PlistValue {
  const doc = new DOMParser().parseFromString(text, 'application/xml')
  const read = (node: Element | null | undefined): PlistValue => {
    if (!node) return null
    switch (node.tagName) {
      case 'string':
        return node.textContent ?? ''
      case 'data':
        return Uint8Array.from(
          atob((node.textContent ?? '').replace(/\s/g, '')),
          c => c.charCodeAt(0)
        )
      case 'dict': {
        const dict: Record<string, PlistValue> = {}
        const children = [...node.children]
        for (let i = 0; i + 1 < children.length; i += 2) {
          dict[children[i]?.textContent ?? ''] = read(children[i + 1])
        }
        return dict
      }
      default:
        return null
    }
  }
  return read(doc.querySelector('plist > *'))
}

const isDict = (
  value: PlistValue | undefined
): value is Record<string, PlistValue> =>
  !!value &&
  typeof value === 'object' &&
  !Array.isArray(value) &&
  !(value instanceof Uint8Array)

function decodeText(value: PlistValue, key: string): string | undefined {
  if (typeof value === 'string') return value
  if (!(value instanceof Uint8Array)) return undefined
  if (key !== 'public.utf16-plain-text') return new TextDecoder().decode(value)
  // UTF-16 data has a BOM; without one macOS writes little-endian.
  const bigEndian = value[0] === 0xfe && value[1] === 0xff
  return new TextDecoder(bigEndian ? 'utf-16be' : 'utf-16le').decode(value)
}

/**
 * Text of a `.textClipping`, or the URL of a `.webloc`. Undefined when the
 * file has no text, for example an old clipping that keeps its data in the
 * resource fork.
 */
export function readClipping(bytes: Uint8Array): string | undefined {
  let root: PlistValue
  try {
    const head = new TextDecoder('latin1').decode(bytes.subarray(0, 8))
    root = head.startsWith('bplist')
      ? parseBinaryPlist(bytes)
      : parseXmlPlist(new TextDecoder().decode(bytes))
  } catch {
    return undefined
  }
  if (!isDict(root)) return undefined
  if (typeof root.URL === 'string') return root.URL

  const data = root['UTI-Data']
  if (!isDict(data)) return undefined
  for (const key of TEXT_KEYS) {
    const text = decodeText(data[key] ?? null, key)
    if (text) return text
  }
  return undefined
}
