import { useLayoutEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { GlassSelect } from './upstream/glass-select'

export function mountGlassSelect(native: HTMLSelectElement, label: string, onFallback: () => void) {
  const host = document.createElement('div')
  host.className = 'zy-official-select'
  native.after(host)
  const originalTabIndex = native.getAttribute('tabindex')
  const originalAriaHidden = native.getAttribute('aria-hidden')
  const restoreAttribute = (name: string, value: string | null) =>
    value == null ? native.removeAttribute(name) : native.setAttribute(name, value)
  let disposed = false
  const root = createRoot(host, { onUncaughtError: () => queueMicrotask(fallback) })
  const removal = new MutationObserver(() => { if (!host.isConnected) dispose() })
  function dispose() {
    if (disposed) return
    disposed = true
    removal.disconnect()
    root.unmount()
    host.remove()
    native.classList.remove('zy-official-select-native')
    restoreAttribute('tabindex', originalTabIndex)
    restoreAttribute('aria-hidden', originalAriaHidden)
  }
  function fallback() {
    dispose()
    if (native.isConnected) onFallback()
  }
  removal.observe(document.body, { childList: true, subtree: true })

  function NativeBridge() {
    const [state, setState] = useState(read)
    function read() {
      return {
        value: native.value || null,
        disabled: native.disabled,
        options: Array.from(native.options, (option) => ({
          value: option.value,
          label: option.label,
          disabled: option.disabled || (option.parentElement instanceof HTMLOptGroupElement && option.parentElement.disabled),
        })),
      }
    }
    useLayoutEffect(() => {
      // The official popup renderer supports using the trigger's CSS fill for both lenses.
      host.querySelector('[data-glass-host]')?.setAttribute('data-glass-fill', '')
      const sync = () => setState(read())
      const observer = new MutationObserver(sync)
      observer.observe(native, { attributes: true, childList: true, subtree: true, characterData: true })
      native.addEventListener('change', sync)
      native.classList.add('zy-official-select-native')
      native.setAttribute('tabindex', '-1')
      native.setAttribute('aria-hidden', 'true')
      return () => { observer.disconnect(); native.removeEventListener('change', sync) }
    }, [])
    return <GlassSelect
      label={label}
      className="zy-official-glass-field"
      options={state.options}
      value={state.value}
      disabled={state.disabled}
      tempo="quick"
      onValueChange={(value) => {
        if (value == null || value === native.value) return
        native.value = value
        native.dispatchEvent(new Event('input', { bubbles: true }))
        native.dispatchEvent(new Event('change', { bubbles: true }))
        setState(read())
      }}
    />
  }

  root.render(<NativeBridge />)
}
