import { describe, it, expect } from 'vitest'
import type { FileDiffMetadata } from '@pierre/diffs'
import type { DiffFile } from '@/types/git-diff'
import {
  findBackendFileStats,
  getFileLineStats,
  getHunkLineStats,
} from './diff-stats'

function createFileDiff(
  overrides: Partial<FileDiffMetadata> = {}
): FileDiffMetadata {
  return {
    name: 'src/example.ts',
    prevName: undefined,
    type: 'change',
    isPartial: true,
    deletionLines: [
      'const before = true\n',
      "name: 'Web Access (Experimental)'\n",
      'icon: Globe\n',
      'switch (pane) {\n',
      "return 'Web Access (Experimental)'\n",
      'default:\n',
    ],
    additionLines: [
      'const before = true\n',
      "name: 'Web Access'\n",
      'icon: Globe\n',
      'switch (pane) {\n',
      "return 'Web Access'\n",
      'default:\n',
    ],
    hunks: [
      {
        collapsedBefore: 0,
        splitLineStart: 0,
        splitLineCount: 3,
        unifiedLineStart: 0,
        unifiedLineCount: 4,
        additionCount: 7,
        additionStart: 10,
        additionLines: 1,
        additionLineIndex: 0,
        deletionCount: 7,
        deletionStart: 10,
        deletionLines: 1,
        deletionLineIndex: 0,
        noEOFCRAdditions: false,
        noEOFCRDeletions: false,
        hunkContent: [
          {
            type: 'context',
            lines: 1,
            additionLineIndex: 0,
            deletionLineIndex: 0,
          },
          {
            type: 'change',
            deletions: 1,
            additions: 1,
            deletionLineIndex: 1,
            additionLineIndex: 1,
          },
          {
            type: 'context',
            lines: 1,
            additionLineIndex: 2,
            deletionLineIndex: 2,
          },
        ],
        hunkContext: undefined,
        hunkSpecs: '@@ -10,7 +10,7 @@',
      },
      {
        collapsedBefore: 0,
        splitLineStart: 0,
        splitLineCount: 3,
        unifiedLineStart: 0,
        unifiedLineCount: 4,
        additionCount: 7,
        additionStart: 20,
        additionLines: 1,
        additionLineIndex: 3,
        deletionCount: 7,
        deletionStart: 20,
        deletionLines: 1,
        deletionLineIndex: 3,
        noEOFCRAdditions: false,
        noEOFCRDeletions: false,
        hunkContent: [
          {
            type: 'context',
            lines: 1,
            additionLineIndex: 3,
            deletionLineIndex: 3,
          },
          {
            type: 'change',
            deletions: 1,
            additions: 1,
            deletionLineIndex: 4,
            additionLineIndex: 4,
          },
          {
            type: 'context',
            lines: 1,
            additionLineIndex: 5,
            deletionLineIndex: 5,
          },
        ],
        hunkContext: undefined,
        hunkSpecs: '@@ -20,7 +20,7 @@',
      },
    ],
    splitLineCount: 6,
    unifiedLineCount: 8,
    ...overrides,
  }
}

describe('getHunkLineStats', () => {
  it('counts actual changed lines, not hunk span sizes', () => {
    const fileDiff = createFileDiff()

    expect(getHunkLineStats(fileDiff.hunks)).toEqual({
      additions: 2,
      deletions: 2,
    })
  })
})

describe('findBackendFileStats', () => {
  it('matches renamed files by current or previous path', () => {
    const backendFiles: DiffFile[] = [
      {
        path: 'src/new-name.ts',
        old_path: 'src/old-name.ts',
        status: 'renamed',
        additions: 3,
        deletions: 1,
        is_binary: false,
        too_large: false,
      },
    ]

    expect(
      findBackendFileStats(
        createFileDiff({
          name: 'src/new-name.ts',
          prevName: 'src/old-name.ts',
        }),
        backendFiles
      )
    ).toEqual({
      additions: 3,
      deletions: 1,
    })
  })
})

describe('getFileLineStats', () => {
  it('prefers backend stats when available', () => {
    const backendFiles: DiffFile[] = [
      {
        path: 'src/example.ts',
        old_path: null,
        status: 'modified',
        additions: 9,
        deletions: 4,
        is_binary: false,
        too_large: false,
      },
    ]

    expect(getFileLineStats(createFileDiff(), backendFiles)).toEqual({
      additions: 9,
      deletions: 4,
    })
  })

  it('falls back to parsed hunk content when backend stats are missing', () => {
    expect(getFileLineStats(createFileDiff())).toEqual({
      additions: 2,
      deletions: 2,
    })
  })
})
