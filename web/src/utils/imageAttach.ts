export interface AgentImageDraft {
  id: string
  name: string
  mimeType: string
  base64: string
  dataUrl: string
  size: number
}

export const MAX_AGENT_IMAGES = 4
export const AGENT_IMAGE_ACCEPT = 'image/png,image/jpeg,image/webp,image/gif'
export const AGENT_IMAGE_MAX_BYTES = 5 * 1024 * 1024
const COMPRESS_THRESHOLD_BYTES = 1.5 * 1024 * 1024
const MAX_EDGE_PX = 2048

export function isSupportedAgentImage(file: File) {
  return ['image/png', 'image/jpeg', 'image/webp', 'image/gif'].includes(file.type)
}

function base64FromDataUrl(dataUrl: string) {
  const comma = dataUrl.indexOf(',')
  return comma >= 0 ? dataUrl.slice(comma + 1) : ''
}

function readAsDataUrl(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : '')
    reader.onerror = () => reject(reader.error ?? new Error('读取图片失败'))
    reader.readAsDataURL(file)
  })
}

function loadImage(dataUrl: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const image = new Image()
    image.onload = () => resolve(image)
    image.onerror = () => reject(new Error('解析图片失败'))
    image.src = dataUrl
  })
}

// compressAgentImage 在保持等比的前提下把长边缩到 2048px，并以 WebP 0.85 重编码。
async function compressAgentImage(file: File, dataUrl: string) {
  const image = await loadImage(dataUrl)
  const longestEdge = Math.max(image.naturalWidth, image.naturalHeight)
  const scale = longestEdge > MAX_EDGE_PX ? MAX_EDGE_PX / longestEdge : 1
  const width = Math.max(1, Math.round(image.naturalWidth * scale))
  const height = Math.max(1, Math.round(image.naturalHeight * scale))
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const context = canvas.getContext('2d')
  if (!context) return null
  context.drawImage(image, 0, 0, width, height)
  let encoded = canvas.toDataURL('image/webp', 0.85)
  if (!encoded.startsWith('data:image/webp')) {
    encoded = canvas.toDataURL('image/jpeg', 0.85)
  }
  if (!encoded.startsWith('data:image/')) return null
  const base64 = base64FromDataUrl(encoded)
  const size = Math.round((base64.length * 3) / 4)
  return { dataUrl: encoded, base64, mimeType: encoded.slice(5, encoded.indexOf(';')), size }
}

export async function prepareAgentImage(file: File): Promise<AgentImageDraft> {
  if (!isSupportedAgentImage(file)) {
    throw new Error('仅支持 PNG、JPEG、WebP、GIF 图片')
  }
  const original = await readAsDataUrl(file)
  if (!original) throw new Error('读取图片失败')
  const compressed = file.type === 'image/gif' ? null : await compressAgentImage(file, original)
  const dataUrl = compressed?.dataUrl ?? original
  const base64 = compressed?.base64 ?? base64FromDataUrl(dataUrl)
  const mimeType = compressed?.mimeType ?? file.type
  const size = compressed?.size ?? file.size
  if (size > AGENT_IMAGE_MAX_BYTES) {
    throw new Error('单张图片不能超过 5MB')
  }
  return {
    id: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
    name: file.name || 'pasted-image.png',
    mimeType,
    base64,
    dataUrl,
    size,
  }
}

export function collectImageFiles(items: DataTransferItemList | FileList | null): File[] {
  if (!items) return []
  const files: File[] = []
  if ('length' in items && typeof (items as FileList).item === 'function') {
    const list = items as FileList
    for (let index = 0; index < list.length; index += 1) {
      const file = list.item(index)
      if (file && isSupportedAgentImage(file)) files.push(file)
    }
    return files
  }
  const transfers = items as DataTransferItemList
  for (let index = 0; index < transfers.length; index += 1) {
    const item = transfers[index]
    if (item.kind !== 'file') continue
    const file = item.getAsFile()
    if (file && isSupportedAgentImage(file)) files.push(file)
  }
  return files
}
