// A modal opened from a popover dismisses it. Its visible opener is then the popover button.
export function restoreDialogFocus(opener: HTMLButtonElement | null) {
  requestAnimationFrame(() => {
    if (!opener?.isConnected || document.activeElement !== document.body) return
    const panel = opener.closest<HTMLElement>('[popover]')
    const target = panel && !panel.matches(':popover-open')
      ? document.querySelector<HTMLButtonElement>(`button[popovertarget="${CSS.escape(panel.id)}"]:not([popovertargetaction="hide"])`)
      : opener
    target?.focus({ preventScroll: true })
  })
}
