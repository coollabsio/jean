import { describe, expect, it } from 'vitest'
import {
  isRemoteImageLoaded,
  isRemoteUrl,
  markRemoteImageLoaded,
} from './remote-image'

describe('isRemoteUrl', () => {
  it.each([
    ['https://cdn.example/a.png', true],
    ['//cdn.example/a.png', true],
    [`${window.location.origin}/api/a.png`, false],
    ['/api/a.png', false],
    ['data:image/png;base64,AA', false],
    ['assets/a.png', false],
    [undefined, false],
  ])('%s is %s', (src, expected) => {
    expect(isRemoteUrl(src)).toBe(expected)
  })
})

describe('remote image loads', () => {
  it('remembers only the image the user loaded', () => {
    expect(isRemoteImageLoaded('https://a.example/x.png')).toBe(false)
    markRemoteImageLoaded('https://a.example/x.png')
    expect(isRemoteImageLoaded('https://a.example/x.png')).toBe(true)
    expect(isRemoteImageLoaded('https://a.example/y.png')).toBe(false)
  })
})
