import { describe, expect, it } from 'vitest'
import { readableTextColor, sanitizeHighlightColor } from './highlight'

describe('readableTextColor', () => {
  it('picks black on light and white on dark backgrounds', () => {
    expect(readableTextColor('#fde047')).toBe('#000000')
    expect(readableTextColor('#ffffff')).toBe('#000000')
    expect(readableTextColor('#1e3a8a')).toBe('#ffffff')
    expect(readableTextColor('#000000')).toBe('#ffffff')
  })
})

describe('sanitizeHighlightColor', () => {
  it('keeps only #rrggbb', () => {
    expect(sanitizeHighlightColor('#FDE047')).toBe('#fde047')
    expect(sanitizeHighlightColor('red')).toBeNull()
    expect(sanitizeHighlightColor('#fff; background: url(x)')).toBeNull()
    expect(sanitizeHighlightColor(undefined)).toBeNull()
  })
})
