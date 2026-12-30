import { memo } from 'react'
import { isImageNoteFile } from '@/lib/image-note-prompt'
import { getFilename, normalizePath } from '@/lib/path-utils'
import { FileMentionBadge } from './FileMentionBadge'
import { ImageLightbox } from './ImageLightbox'
import { SkillBadge } from './SkillBadge'
import { TextFileLightbox } from './TextFileLightbox'
import { IMAGE_THUMBNAIL_CLASS } from './attachment-chip-styles'
import {
  extractDirectoryMentionPaths,
  extractFileMentionPaths,
  extractImagePaths,
  extractSkillPaths,
  extractTextFilePaths,
} from './message-content-utils'

/** `/x/skills/react/SKILL.md` -> `react` */
function skillName(path: string): string {
  const parts = normalizePath(path).split('/')
  const index = parts.indexOf('skills')
  return (index >= 0 && parts[index + 1]) || path
}

/**
 * Attachments of a sent prompt, in the same order as in the composer:
 * directories, files and skills on the first line, then image notes and
 * pasted texts, then images.
 */
export const SentAttachments = memo(function SentAttachments({
  content,
  sessionId,
  worktreePath,
  serverId,
}: {
  /** Prompt text with the attachment markers. */
  content: string
  /** Session whose image gallery the attached images open. */
  sessionId: string
  /** File mentions need it to resolve their path; without it they are hidden. */
  worktreePath?: string
  serverId?: string
}) {
  const directories = worktreePath ? extractDirectoryMentionPaths(content) : []
  const files = worktreePath ? extractFileMentionPaths(content) : []
  const skills = extractSkillPaths(content)
  const texts = [...new Set(extractTextFilePaths(content))].map(path => ({
    path,
    isNote: isImageNoteFile(getFilename(path)),
  }))
  const sortedTexts = [
    ...texts.filter(text => text.isNote),
    ...texts.filter(text => !text.isNote),
  ]
  const images = [...new Set(extractImagePaths(content))]

  return (
    <>
      {directories.length + files.length + skills.length > 0 && (
        <div className="flex flex-wrap gap-2 mb-2">
          {worktreePath &&
            directories.map(path => (
              <FileMentionBadge
                key={`dir:${path}`}
                path={path}
                worktreePath={worktreePath}
                isDirectory
              />
            ))}
          {worktreePath &&
            files.map(path => (
              <FileMentionBadge
                key={`file:${path}`}
                path={path}
                worktreePath={worktreePath}
                serverId={serverId}
              />
            ))}
          {skills.map(path => (
            <SkillBadge
              key={`skill:${path}`}
              skill={{ id: path, name: skillName(path), path }}
              serverId={serverId}
            />
          ))}
        </div>
      )}
      {sortedTexts.length > 0 && (
        <div className="flex flex-wrap gap-2 mb-2">
          {sortedTexts.map(({ path }) => (
            <TextFileLightbox
              key={path}
              path={path}
              sessionId={sessionId}
              serverId={serverId}
            />
          ))}
        </div>
      )}
      {images.length > 0 && (
        <div className="flex flex-wrap gap-2 mb-2">
          {images.map((path, index) => (
            <ImageLightbox
              key={path}
              src={path}
              galleryPaths={images}
              sessionId={sessionId}
              serverId={serverId}
              alt={`Attached image ${index + 1}`}
              thumbnailClassName={IMAGE_THUMBNAIL_CLASS}
            />
          ))}
        </div>
      )}
    </>
  )
})
