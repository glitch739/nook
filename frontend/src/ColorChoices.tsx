import { useEffect, useRef } from 'react'
import { SELECT_COLORS } from './selectColors'
import './ColorChoices.css'

// The native color input behind the "custom color" swatch. React's
// onChange on <input type="color"> fires on every drag movement inside
// the OS picker, which would save (one request each) continuously --
// the native `change` event fires once, when the picker is dismissed.
function CustomColorInput({ color, onPick }: { color: string; onPick: (color: string) => void }) {
  const ref = useRef<HTMLInputElement>(null)
  const onPickRef = useRef(onPick)
  useEffect(() => {
    onPickRef.current = onPick
  })
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const handler = () => onPickRef.current(el.value)
    el.addEventListener('change', handler)
    return () => el.removeEventListener('change', handler)
  }, [])
  return <input ref={ref} type="color" defaultValue={/^#[0-9a-f]{6}$/i.test(color) ? color : '#888888'} />
}

// The swatch grid (presets + custom color) shared by the status and
// person popovers and the editor's highlighter. onPick's `done` is true
// for a preset click (close the grid) and false for the custom picker
// (it may be adjusted again). An empty `color` marks no swatch current.
export default function ColorChoices({
  color,
  onPick,
  colors = SELECT_COLORS,
}: {
  color: string
  onPick: (color: string, done: boolean) => void
  colors?: string[]
}) {
  return (
    <div className="select-color-picker">
      {colors.map((c) => (
        <button
          key={c}
          type="button"
          className={'select-color-choice' + (c === color ? ' is-current' : '')}
          style={{ background: c }}
          aria-label={`Color ${c}`}
          onClick={() => onPick(c, true)}
        />
      ))}
      <label className={'select-color-custom' + (!color || colors.includes(color) ? '' : ' is-current')} title="Custom color">
        <CustomColorInput color={color} onPick={(c) => onPick(c, false)} />
      </label>
    </div>
  )
}
