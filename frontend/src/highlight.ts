import Highlight from '@tiptap/extension-highlight'

// Word-style highlighter colors, offered in the editor toolbar next to a
// custom color.
export const HIGHLIGHT_COLORS = [
  '#fde047', '#86efac', '#67e8f9', '#f9a8d4', '#93c5fd',
  '#fca5a5', '#c4b5fd', '#d1d5db', '#1e3a8a', '#111827',
]

const HEX = /^#[0-9a-f]{6}$/i

// Black or white, whichever reads better on `hex` (WCAG contrast ratio),
// so highlighted text stays readable in any theme and on any custom color.
export function readableTextColor(hex: string): '#000000' | '#ffffff' {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
  })
  const l = 0.2126 * r + 0.7152 * g + 0.0722 * b
  // Contrast with black is (l+0.05)/0.05, with white 1.05/(l+0.05).
  return (l + 0.05) / 0.05 >= 1.05 / (l + 0.05) ? '#000000' : '#ffffff'
}

// The color arrives from other collaborators and pasted HTML and ends up
// in a style attribute, so only plain #rrggbb is kept.
export function sanitizeHighlightColor(color: unknown): string | null {
  return typeof color === 'string' && HEX.test(color) ? color.toLowerCase() : null
}

export const NookHighlight = Highlight.extend({
  addAttributes() {
    return {
      color: {
        default: null,
        parseHTML: (el) => sanitizeHighlightColor(el.getAttribute('data-color')),
        renderHTML: (attrs) => {
          const color = sanitizeHighlightColor(attrs.color)
          if (!color) return {}
          return { 'data-color': color, style: `background-color: ${color}; color: ${readableTextColor(color)}` }
        },
      },
    }
  },
}).configure({ multicolor: true })
