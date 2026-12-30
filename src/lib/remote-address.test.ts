import { describe, expect, it } from 'vitest'
import {
  filterSshHosts,
  formatSshAddress,
  parseRemoteAddress,
} from './remote-address'

describe('parseRemoteAddress', () => {
  it.each([
    ['ubuntu@192.168.1.50', { user: 'ubuntu', host: '192.168.1.50' }],
    [' root@build-fra:2222 ', { user: 'root', host: 'build-fra', port: 2222 }],
    ['ssh://me@host.example.com/', { user: 'me', host: 'host.example.com' }],
    ['me@[fd7a::1]:22', { user: 'me', host: 'fd7a::1', port: 22 }],
  ])('reads %s as SSH', (raw, expected) => {
    expect(parseRemoteAddress(raw)).toEqual({ kind: 'ssh', ...expected })
  })

  it('reads a web address and takes the token out of it', () => {
    expect(
      parseRemoteAddress('https://jean.example.com/?token=secret')
    ).toEqual({
      kind: 'url',
      name: '',
      url: 'https://jean.example.com',
      token: 'secret',
    })
  })

  it('reads a pairing link', () => {
    expect(
      parseRemoteAddress(
        'jean://pair?url=http%3A%2F%2Fbox%3A3456&token=t&name=Box'
      )
    ).toEqual({ kind: 'url', url: 'http://box:3456', token: 't', name: 'Box' })
  })

  it.each([
    '',
    'ubuntu@',
    'devserver',
    '-oProxyCommand=x@host',
    'me@-oProxyCommand=x',
    'me@host:70000',
    'me@host; rm',
    'https://',
    'ftp://host',
  ])('rejects %j', raw => {
    expect(parseRemoteAddress(raw)).toBeNull()
  })

  it('round-trips an SSH address', () => {
    for (const address of ['me@host', 'me@host:2222', 'me@[fd7a::1]:2222']) {
      const target = parseRemoteAddress(address)
      expect(target?.kind === 'ssh' && formatSshAddress(target)).toBe(address)
    }
  })
})

it('filters SSH hosts by alias and host name', () => {
  const hosts = [
    { alias: 'build', hostName: '10.0.4.7', user: null, port: null },
    { alias: 'home', hostName: null, user: null, port: null },
  ]
  expect(filterSshHosts(hosts, '10.0').map(h => h.alias)).toEqual(['build'])
  expect(filterSshHosts(hosts, 'HOM').map(h => h.alias)).toEqual(['home'])
  expect(filterSshHosts(hosts, ' ')).toHaveLength(2)
})
