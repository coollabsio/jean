import { describe, expect, it } from 'vitest'
import { buildPairingLink, parsePairingLink } from './pairing-link'

describe('buildPairingLink', () => {
  it('encodes the server URL and the token as the phone app reads them', () => {
    const link = buildPairingLink('http://100.64.0.2:3456/', 'a+b&c')
    expect(link).toBe(
      'jean://pair?url=http%3A%2F%2F100.64.0.2%3A3456&token=a%2Bb%26c'
    )
    const params = new URL(link ?? '').searchParams
    expect(params.get('url')).toBe('http://100.64.0.2:3456')
    expect(params.get('token')).toBe('a+b&c')
  })

  it('adds the machine name so the phone does not show the IP', () => {
    const link = buildPairingLink('http://100.64.0.2:3456', 't', ' devbox ')
    expect(parsePairingLink(link ?? '')?.name).toBe('devbox')
  })

  it('keeps a reverse proxy path and drops the query', () => {
    expect(buildPairingLink('https://h.example/jean/?x=1', '')).toBe(
      'jean://pair?url=https%3A%2F%2Fh.example%2Fjean'
    )
  })

  it('refuses what is not an http(s) URL', () => {
    expect(buildPairingLink('', 't')).toBeNull()
    expect(buildPairingLink('localhost:3456', 't')).toBeNull()
    expect(buildPairingLink('javascript:alert(1)', 't')).toBeNull()
  })
})

describe('parsePairingLink', () => {
  it('reads back what buildPairingLink writes', () => {
    const link = buildPairingLink('https://h.example/jean/', 'a+b&c') ?? ''
    expect(parsePairingLink(`  ${link}\n`)).toEqual({
      url: 'https://h.example/jean',
      token: 'a+b&c',
      name: '',
    })
  })

  it('reads an optional name', () => {
    expect(
      parsePairingLink(
        'jean://pair?url=http%3A%2F%2F10.0.0.2%3A3456&name=%20Work%20'
      )
    ).toEqual({ url: 'http://10.0.0.2:3456', token: '', name: 'Work' })
  })

  it('refuses other links and unsafe server URLs', () => {
    expect(parsePairingLink('https://h.example/?token=x')).toBeNull()
    expect(parsePairingLink('jean://other?url=http%3A%2F%2Fh')).toBeNull()
    expect(parsePairingLink('jean://pair?url=javascript%3Aalert(1)')).toBeNull()
    expect(parsePairingLink('jean://pair')).toBeNull()
    expect(parsePairingLink('not a link')).toBeNull()
  })
})
