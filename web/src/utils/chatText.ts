export const chatLimit = 2000
export const speechLimit = 160
export const lengthOf = (value: string) => Array.from(value).length

export interface Fragment {
  kind: 'text' | 'link' | 'hidden'
  value: string
}

// Parse spoilers first, including unclosed ones, so neither the anchor nor
// assistive announcements expose a hidden URL. No HTML or remote previews.
export function fragments(text: string): Fragment[] {
  const result: Fragment[] = []
  text.split('||').forEach((piece, i) => {
    if (i % 2) {
      result.push({ kind: 'hidden', value: piece })
      return
    }
    for (const value of piece.split(/(?<![^\s([{])(https?:\/\/[^\s<>"']+)/giu)) {
      if (!value) continue
      let link = false
      if (/^https?:\/\//i.test(value)) {
        try {
          const url = new URL(value)
          link = !!url.hostname && !url.username && !url.password && !value.includes('\\')
        } catch {
          /* Invalid addresses are plain text. */
        }
      }
      result.push({ kind: link ? 'link' : 'text', value })
    }
  })
  return result
}

export function visibleText(text: string) {
  return fragments(text)
    .map((part) => (part.kind === 'hidden' ? ' ' : part.value))
    .join('')
}

export function spokenText(text: string) {
  return fragments(text)
    .map((part) => (part.kind === 'text' ? part.value : ' '))
    .join(' ')
    .replace(/<[^>]*>|\S*(?:\w+:\/\/|www\.|@|[\p{L}\d]\.[\p{L}\d]{2,}|\d+\.\d+\.\d+\.\d+)\S*/giu, ' ')
    .replace(/[*_~`#<>[\]{}|\\]/gu, ' ')
    .replace(/(.)\1{3,}/gu, '$1')
    .replace(/\s+/gu, ' ')
    .trim()
}

export function speakable(text: string) {
  return lengthOf(text.trim()) <= speechLimit && /[\p{L}\p{N}]/u.test(spokenText(text))
}
