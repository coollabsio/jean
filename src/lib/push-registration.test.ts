import { describe, expect, it } from 'vitest'
import type { ServerConnectionSnapshot } from '@/lib/server-connections'
import type { PushNotificationKind } from '@/types/preferences'
import { LOCAL_SERVER_ID, type ServerId } from '@/types/server-resource'
import {
  onlineRemoteServers,
  planPushSync,
  type PushState,
} from './push-registration'

const a = 'server-a' as ServerId
const b = 'server-b' as ServerId
const c = 'server-c' as ServerId
const registered = (
  device: string,
  hideContent = false,
  mutedKinds: PushNotificationKind[] = [],
  awayMinutes = 1
): PushState => ({
  kind: 'registered',
  device,
  hideContent,
  mutedKinds,
  awayMinutes,
})
const unregistered: PushState = { kind: 'unregistered' }

describe('planPushSync', () => {
  it('registers every online machine that does not have the device yet', () => {
    const applied = new Map<ServerId, PushState>([[a, registered('d1')]])
    expect(planPushSync([a, b], applied, registered('d1'))).toEqual({
      apply: [b],
      forget: [],
    })
  })

  it('registers again when the device changes', () => {
    const applied = new Map<ServerId, PushState>([
      [a, registered('d1')],
      [b, registered('d1')],
    ])
    expect(planPushSync([a, b], applied, registered('d2')).apply).toEqual([
      a,
      b,
    ])
  })

  it('registers again when the hide-names option changes', () => {
    const applied = new Map<ServerId, PushState>([
      [a, registered('d1')],
      [b, registered('d1', true)],
    ])
    expect(planPushSync([a, b], applied, registered('d1', true)).apply).toEqual(
      [a]
    )
  })

  it('registers again when the muted notification types change', () => {
    const applied = new Map<ServerId, PushState>([
      [a, registered('d1', false, ['failed'])],
      [b, registered('d1', false, ['failed', 'finished'])],
    ])
    expect(
      planPushSync(
        [a, b],
        applied,
        registered('d1', false, ['failed', 'finished'])
      ).apply
    ).toEqual([a])
  })

  it('registers again when the away time changes', () => {
    const applied = new Map<ServerId, PushState>([
      [a, registered('d1', false, [], 5)],
      [b, registered('d1', false, [], 15)],
    ])
    expect(
      planPushSync([a, b], applied, registered('d1', false, [], 15)).apply
    ).toEqual([a])
  })

  it('unregisters registered machines when notifications are turned off', () => {
    const applied = new Map<ServerId, PushState>([
      [a, registered('d1')],
      [b, unregistered],
    ])
    expect(planPushSync([a, b], applied, unregistered).apply).toEqual([a])
  })

  it('forgets machines that went offline, so they are told again when back', () => {
    const applied = new Map<ServerId, PushState>([
      [a, registered('d1')],
      [c, registered('d1')],
    ])
    const plan = planPushSync([a], applied, registered('d1'))
    expect(plan).toEqual({ apply: [], forget: [c] })
  })
})

describe('onlineRemoteServers', () => {
  it('keeps only online remote machines', () => {
    const snapshot = (
      serverId: ServerId,
      status: ServerConnectionSnapshot['status']
    ): [ServerId, ServerConnectionSnapshot] => [
      serverId,
      {
        serverId,
        name: serverId,
        status,
        lastConnectedAt: null,
        syncing: false,
        error: null,
        appVersion: null,
        capabilities: {},
      },
    ]
    const snapshots = new Map([
      snapshot(LOCAL_SERVER_ID, 'local'),
      snapshot(a, 'online'),
      snapshot(b, 'offline'),
      snapshot(c, 'connecting'),
    ])
    expect(onlineRemoteServers(snapshots)).toEqual([a])
  })
})
