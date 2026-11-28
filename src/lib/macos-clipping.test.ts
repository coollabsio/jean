import { describe, expect, it } from 'vitest'
import { isClippingFilename, readClipping } from './macos-clipping'

// Fixtures made with Python's plistlib, which writes the same binary and XML
// property list formats as macOS Finder.
const bytes = (base64: string) =>
  Uint8Array.from(atob(base64), c => c.charCodeAt(0))

const TEXT_CLIPPING = bytes(
  'YnBsaXN0MDDSAQIDCFhVVEktRGF0YV5VVEktRGF0YS1PcmRlctIEBQYHXxAXcHVibGljLnV0ZjE2LXBsYWluLXRleHRfEBZwdWJsaWMudXRmOC1wbGFpbi10ZXh0QngAbxARAHsAIgBuAGEAbQBlACIAOgAiAEsAZQBuAOkAICcoACIAfaEFCA0WJSpEXWCFAAAAAAAAAQEAAAAAAAAACQAAAAAAAAAAAAAAAAAAAIc='
)
const UTF16_DATA_CLIPPING = bytes(
  'YnBsaXN0MDDRAQJYVVRJLURhdGHRAwRfEBdwdWJsaWMudXRmMTYtcGxhaW4tdGV4dE8QEv7/AGgAaQAgAHQAaABlAHIAZQgLFBcxAAAAAAAAAQEAAAAAAAAABQAAAAAAAAAAAAAAAAAAAEY='
)
const WEBLOC = bytes(
  'YnBsaXN0MDDRAQJTVVJMXxAVaHR0cHM6Ly90M3RoZW1lcy5jb20vCAsPAAAAAAAAAQEAAAAAAAAAAwAAAAAAAAAAAAAAAAAAACc='
)
const XML_WEBLOC = bytes(
  'PD94bWwgdmVyc2lvbj0iMS4wIiBlbmNvZGluZz0iVVRGLTgiPz4KPCFET0NUWVBFIHBsaXN0IFBVQkxJQyAiLS8vQXBwbGUvL0RURCBQTElTVCAxLjAvL0VOIiAiaHR0cDovL3d3dy5hcHBsZS5jb20vRFREcy9Qcm9wZXJ0eUxpc3QtMS4wLmR0ZCI+CjxwbGlzdCB2ZXJzaW9uPSIxLjAiPgo8ZGljdD4KCTxrZXk+VVJMPC9rZXk+Cgk8c3RyaW5nPmh0dHBzOi8vZXhhbXBsZS5jb20vP2E9MSZhbXA7Yj0yPC9zdHJpbmc+CjwvZGljdD4KPC9wbGlzdD4K'
)
const IMAGE_CLIPPING = bytes(
  'YnBsaXN0MDDRAQJYVVRJLURhdGHRAwRacHVibGljLnBuZ0SJUE5HCAsUFyIAAAAAAAABAQAAAAAAAAAFAAAAAAAAAAAAAAAAAAAAJw=='
)

describe('readClipping', () => {
  it('reads the UTF-8 text of a text clipping, with non-ASCII', () => {
    expect(readClipping(TEXT_CLIPPING)).toBe('{"name":"Kené ✨"}')
  })

  it('decodes UTF-16 data with a byte order mark', () => {
    expect(readClipping(UTF16_DATA_CLIPPING)).toBe('hi there')
  })

  it('reads the URL of binary and XML .webloc files', () => {
    expect(readClipping(WEBLOC)).toBe('https://t3themes.com/')
    expect(readClipping(XML_WEBLOC)).toBe('https://example.com/?a=1&b=2')
  })

  it('returns undefined when there is no text', () => {
    expect(readClipping(IMAGE_CLIPPING)).toBeUndefined()
    expect(readClipping(new Uint8Array())).toBeUndefined()
    expect(readClipping(TEXT_CLIPPING.slice(0, 40))).toBeUndefined()
  })
})

it('isClippingFilename matches clipping extensions in any case', () => {
  expect(isClippingFilename('/Users/a/Pasted.textClipping')).toBe(true)
  expect(isClippingFilename('link.WEBLOC')).toBe(true)
  expect(isClippingFilename('notes.txt')).toBe(false)
})
