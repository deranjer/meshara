import { useState } from 'react'
import { fileURL } from './api'
import { PreviewIcon } from './ProjectFields'

export function FileThumbnail({ fileId, modified, format, size = 32 }: {
  fileId?: number; modified?: string; format?: string; size?: number
}) {
  const [failed, setFailed] = useState<string>()
  const source = fileId ? fileURL(fileId, 'image') + (modified ? `?v=${encodeURIComponent(modified)}` : '') : undefined
  if (!source || source === failed) return <PreviewIcon format={format} size={size} />
  return <img src={source} loading="lazy" alt="" onError={() => setFailed(source)} />
}
